"""Unit tests for lightweight X RSS Bridge."""

from __future__ import annotations

import json
import tempfile
import unittest
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from http import HTTPStatus
from pathlib import Path

from aiohttp.test_utils import AioHTTPTestCase

from server import TweetItem, XBridgeError, XUserRef, create_app, parse_cookies_source, render_rss_xml


class FakeXBackend:
    def __init__(self, connected: bool = True):
        self.connected = connected
        self.home_calls = 0
        self.followed: list[str] = []
        self.unfollowed: list[str] = []
        self.list_added: list[tuple[str, str]] = []
        self.list_removed: list[tuple[str, str]] = []
        self.fail_with: XBridgeError | None = None

    async def is_connected(self) -> bool:
        return self.connected

    async def get_home_latest(self, count: int) -> list[TweetItem]:
        if self.fail_with:
            raise self.fail_with
        self.home_calls += 1
        return [
            TweetItem(
                tweet_id="1001",
                author_name="Alice & Co",
                author_handle="alice",
                text="Hello <RSS> & world!\nSecond line",
                created_at=datetime(2026, 12, 1, 10, 0, 0, tzinfo=timezone.utc),
                url="https://x.com/alice/status/1001",
                media_urls=("https://pbs.twimg.com/media/abc.jpg",),
                quoted_author="bob",
                quoted_text="Original thought",
                quoted_url="https://x.com/bob/status/999",
            )
        ]

    async def get_user_tweets(self, handle: str, count: int) -> tuple[XUserRef, list[TweetItem]]:
        if self.fail_with:
            raise self.fail_with
        if handle == "missing":
            raise XBridgeError(HTTPStatus.NOT_FOUND, "account not found")
        return XUserRef(user_id="42", handle=handle, name="Demo User"), [
            TweetItem(
                tweet_id="2001",
                author_name="Demo User",
                author_handle=handle,
                text="User post",
                created_at=datetime(2026, 12, 1, 11, 0, 0, tzinfo=timezone.utc),
                url=f"https://x.com/{handle}/status/2001",
            )
        ]

    async def get_list_tweets(self, list_id: str, count: int) -> list[TweetItem]:
        if self.fail_with:
            raise self.fail_with
        return [
            TweetItem(
                tweet_id="3001",
                author_name="List Author",
                author_handle="listauthor",
                text=f"From list {list_id}",
                created_at=datetime(2026, 12, 1, 12, 0, 0, tzinfo=timezone.utc),
                url="https://x.com/listauthor/status/3001",
            )
        ]

    async def follow_user(self, handle: str) -> XUserRef:
        self.followed.append(handle)
        return XUserRef(user_id="777", handle=handle, name="Target")

    async def unfollow_user(self, handle: str) -> XUserRef:
        self.unfollowed.append(handle)
        return XUserRef(user_id="777", handle=handle, name="Target")

    async def add_list_member(self, list_id: str, handle: str) -> XUserRef:
        self.list_added.append((list_id, handle))
        return XUserRef(user_id="888", handle=handle)

    async def remove_list_member(self, list_id: str, handle: str) -> XUserRef:
        self.list_removed.append((list_id, handle))
        return XUserRef(user_id="888", handle=handle)


class CookieParsingTest(unittest.TestCase):
    def test_parse_dict_array_file_and_env(self) -> None:
        self.assertEqual(
            parse_cookies_source(cookies_json='{"auth_token": "tok1", "ct0": "csrf1"}'),
            {"auth_token": "tok1", "ct0": "csrf1"},
        )
        arr = json.dumps([{"name": "auth_token", "value": "tok2"}, {"name": "ct0", "value": "csrf2"}])
        self.assertEqual(parse_cookies_source(cookies_json=arr), {"auth_token": "tok2", "ct0": "csrf2"})
        with tempfile.TemporaryDirectory() as td:
            fp = Path(td) / "cookies.json"
            fp.write_text('{"auth_token": "filetok"}', encoding="utf-8")
            self.assertEqual(
                parse_cookies_source(cookies_file=str(fp), ct0="envcsrf"),
                {"auth_token": "filetok", "ct0": "envcsrf"},
            )

    def test_render_valid_rss_xml(self) -> None:
        xml_text = render_rss_xml(
            title="Test & Feed",
            link="https://x.com/home",
            description="Desc",
            items=[
                TweetItem(
                    tweet_id="1",
                    author_name="A & B",
                    author_handle="ab",
                    text="x < y & z > 0",
                    created_at=datetime(2026, 12, 1, 9, 0, 0, tzinfo=timezone.utc),
                    url="https://x.com/ab/status/1",
                )
            ],
        )
        root = ET.fromstring(xml_text)
        self.assertEqual(root.tag, "rss")
        items = root.findall("./channel/item")
        self.assertEqual(len(items), 1)
        self.assertEqual(items[0].findtext("guid"), "https://x.com/ab/status/1")


class BridgeHTTPTest(AioHTTPTestCase):
    async def get_application(self):
        self.backend = FakeXBackend()
        self.now_mono = 100.0
        return create_app(
            self.backend,
            cache_ttl_seconds=60.0,
            write_cooldown_seconds=10.0,
            daily_follow_limit=2,
            daily_unfollow_limit=2,
            clock=lambda: self.now_mono,
            now_utc=lambda: datetime(2026, 12, 1, 12, 0, 0, tzinfo=timezone.utc),
        )

    async def test_status_and_rss_routes_with_cache(self) -> None:
        resp = await self.client.get("/status")
        self.assertEqual(resp.status, 200)
        self.assertEqual(await resp.json(), {"connected": True, "mode": "twikit"})

        r1 = await self.client.get("/twitter/home_latest")
        self.assertEqual(r1.status, 200)
        self.assertEqual(r1.content_type, "application/rss+xml")
        root = ET.fromstring(await r1.text())
        self.assertEqual(len(root.findall("./channel/item")), 1)
        self.assertEqual(self.backend.home_calls, 1)

        # Cached hit within TTL
        r2 = await self.client.get("/twitter/home_latest")
        self.assertEqual(r2.status, 200)
        self.assertEqual(self.backend.home_calls, 1)

        # User & list routes
        ru = await self.client.get("/twitter/user/demo")
        self.assertEqual(ru.status, 200)
        self.assertIn("https://x.com/demo/status/2001", await ru.text())

        rl = await self.client.get("/twitter/list/123456")
        self.assertEqual(rl.status, 200)
        self.assertIn("From list 123456", await rl.text())

        # 404 propagation
        r404 = await self.client.get("/twitter/user/missing")
        self.assertEqual(r404.status, 404)

    async def test_follow_unfollow_cooldown_and_daily_limit(self) -> None:
        r1 = await self.client.post("/x/follow", json={"handle": "@openai"})
        self.assertEqual(r1.status, 200)
        d1 = await r1.json()
        self.assertTrue(d1["ok"])
        self.assertEqual(d1["handle"], "openai")
        self.assertEqual(d1["daily_remaining"], 1)

        # Immediate second write hits cooldown (429)
        r_cool = await self.client.post("/x/follow", json={"handle": "anthropicai"})
        self.assertEqual(r_cool.status, 429)

        # Advance past cooldown -> succeeds and hits daily limit (2/2)
        self.now_mono += 15.0
        r2 = await self.client.post("/x/follow", json={"handle": "anthropicai"})
        self.assertEqual(r2.status, 200)
        self.assertEqual((await r2.json())["daily_remaining"], 0)

        # Third follow same day -> rejected with 429
        self.now_mono += 15.0
        r3 = await self.client.post("/x/follow", json={"handle": "googledeepmind"})
        self.assertEqual(r3.status, 429)

        # Unfollow has its own daily quota
        ru = await self.client.post("/x/unfollow", json={"handle": "openai"})
        self.assertEqual(ru.status, 200)
        self.assertEqual(self.backend.unfollowed, ["openai"])

        # List add/remove
        self.now_mono += 15.0
        ra = await self.client.post("/x/list/add", json={"list_id": "999", "handle": "openai"})
        self.assertEqual(ra.status, 200)
        self.assertEqual(self.backend.list_added, [("999", "openai")])


if __name__ == "__main__":
    unittest.main()
