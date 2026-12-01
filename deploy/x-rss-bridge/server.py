"""Lightweight self-hosted X (Twitter) RSS 2.0 bridge & controlled write API.

Designed as a low-memory (~80MB) replacement for Chromium+VNC+RSSHub inside
messageFeed K3s clusters. Exposes standard RSS 2.0 XML feeds compatible with
internal/service/community_x.go on port 1201 plus rate-limited write endpoints
for controlled Agent follow/unfollow and List curation.
"""

from __future__ import annotations

import asyncio
import email.utils
import html
import json
import logging
import os
import re
import time
from dataclasses import dataclass, field
from datetime import datetime, timezone
from http import HTTPStatus
from pathlib import Path
from typing import Any, Awaitable, Callable, Protocol
from xml.sax.saxutils import escape as xml_escape

from aiohttp import web

HANDLE_PATTERN = re.compile(r"^[A-Za-z0-9_]{1,15}$")
LIST_ID_PATTERN = re.compile(r"^[0-9]{1,24}$")

DEFAULT_PORT = 1201
DEFAULT_CACHE_TTL_SECONDS = 180
DEFAULT_WRITE_COOLDOWN_SECONDS = 10.0
DEFAULT_DAILY_FOLLOW_LIMIT = 10
DEFAULT_DAILY_UNFOLLOW_LIMIT = 20
DEFAULT_FEED_COUNT = 20

logger = logging.getLogger("x-rss-bridge")


@dataclass(frozen=True)
class TweetItem:
    tweet_id: str
    author_name: str
    author_handle: str
    text: str
    created_at: datetime
    url: str
    media_urls: tuple[str, ...] = ()
    quoted_author: str = ""
    quoted_text: str = ""
    quoted_url: str = ""


@dataclass(frozen=True)
class XUserRef:
    user_id: str
    handle: str
    name: str = ""


class XBridgeError(Exception):
    def __init__(self, status: int, message: str):
        super().__init__(message)
        self.status = status
        self.message = message


class XBackend(Protocol):
    async def is_connected(self) -> bool: ...
    async def get_home_latest(self, count: int) -> list[TweetItem]: ...
    async def get_user_tweets(self, handle: str, count: int) -> tuple[XUserRef, list[TweetItem]]: ...
    async def get_list_tweets(self, list_id: str, count: int) -> list[TweetItem]: ...
    async def follow_user(self, handle: str) -> XUserRef: ...
    async def unfollow_user(self, handle: str) -> XUserRef: ...
    async def add_list_member(self, list_id: str, handle: str) -> XUserRef: ...
    async def remove_list_member(self, list_id: str, handle: str) -> XUserRef: ...


def parse_cookies_source(
    *,
    cookies_file: str = "",
    cookies_json: str = "",
    auth_token: str = "",
    ct0: str = "",
) -> dict[str, str]:
    """Load X cookies from file, JSON string (dict or Cookie-Editor list), or env tokens."""
    raw_json = cookies_json.strip()
    if not raw_json and cookies_file.strip():
        path = Path(cookies_file.strip())
        if path.is_file():
            raw_json = path.read_text(encoding="utf-8").strip()

    cookies: dict[str, str] = {}
    if raw_json:
        parsed = json.loads(raw_json)
        if isinstance(parsed, dict):
            for k, v in parsed.items():
                if isinstance(k, str) and v is not None and str(v).strip():
                    cookies[k.strip()] = str(v).strip()
        elif isinstance(parsed, list):
            for entry in parsed:
                if not isinstance(entry, dict):
                    continue
                name = str(entry.get("name", "")).strip()
                value = str(entry.get("value", "")).strip()
                if name and value:
                    cookies[name] = value
        else:
            raise ValueError("X cookies JSON must be an object or array")

    if auth_token.strip():
        cookies["auth_token"] = auth_token.strip()
    if ct0.strip():
        cookies["ct0"] = ct0.strip()
    return cookies


def parse_x_datetime(value: Any) -> datetime:
    if isinstance(value, datetime):
        return value.astimezone(timezone.utc) if value.tzinfo else value.replace(tzinfo=timezone.utc)
    text = str(value or "").strip()
    if not text:
        return datetime.now(timezone.utc)
    # Twitter standard format: "Mon Dec 01 12:34:56 +0000 2026"
    for fmt in ("%a %b %d %H:%M:%S %z %Y", "%Y-%m-%dT%H:%M:%S%z", "%Y-%m-%dT%H:%M:%SZ"):
        try:
            dt = datetime.strptime(text, fmt)
            return dt.astimezone(timezone.utc) if dt.tzinfo else dt.replace(tzinfo=timezone.utc)
        except ValueError:
            continue
    try:
        return email.utils.parsedate_to_datetime(text).astimezone(timezone.utc)
    except Exception:
        return datetime.now(timezone.utc)


def render_rss_xml(
    *,
    title: str,
    link: str,
    description: str,
    items: list[TweetItem],
    now: datetime | None = None,
) -> str:
    """Render standard RSS 2.0 XML with dc:creator, RFC 822 pubDate, and safe escaping."""
    build_time = (now or datetime.now(timezone.utc)).astimezone(timezone.utc)
    lines = [
        '<?xml version="1.0" encoding="UTF-8"?>',
        '<rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/">',
        "  <channel>",
        f"    <title>{xml_escape(title)}</title>",
        f"    <link>{xml_escape(link)}</link>",
        f"    <description>{xml_escape(description)}</description>",
        f"    <lastBuildDate>{email.utils.format_datetime(build_time, usegmt=True)}</lastBuildDate>",
        "    <generator>messageFeed-x-rss-bridge</generator>",
    ]
    for item in items:
        first_line = next((ln.strip() for ln in item.text.splitlines() if ln.strip()), "")
        item_title = first_line[:120] if first_line else f"@{item.author_handle} ({item.tweet_id})"
        desc_parts = [f"<p>{html.escape(item.text).replace(chr(10), '<br/>')}</p>"]
        if item.quoted_text:
            quote_head = f"<strong>@{html.escape(item.quoted_author)}</strong>: " if item.quoted_author else ""
            quote_link = (
                f' <a href="{html.escape(item.quoted_url, quote=True)}">[原帖]</a>' if item.quoted_url else ""
            )
            desc_parts.append(
                f"<blockquote>{quote_head}{html.escape(item.quoted_text).replace(chr(10), '<br/>')}{quote_link}</blockquote>"
            )
        for media_url in item.media_urls:
            if media_url.startswith(("http://", "https://")):
                desc_parts.append(f'<p><img src="{html.escape(media_url, quote=True)}" referrerpolicy="no-referrer"/></p>')

        body_html = "".join(desc_parts)
        pub_date = email.utils.format_datetime(item.created_at.astimezone(timezone.utc), usegmt=True)
        creator = f"{item.author_name} (@{item.author_handle})" if item.author_name else f"@{item.author_handle}"
        lines.extend(
            [
                "    <item>",
                f"      <title>{xml_escape(item_title)}</title>",
                f"      <link>{xml_escape(item.url)}</link>",
                f'      <guid isPermaLink="true">{xml_escape(item.url)}</guid>',
                f"      <dc:creator>{xml_escape(creator)}</dc:creator>",
                f"      <pubDate>{pub_date}</pubDate>",
                f"      <description>{xml_escape(body_html)}</description>",
                "    </item>",
            ]
        )
    lines.extend(["  </channel>", "</rss>"])
    return "\n".join(lines) + "\n"


def _classify_twikit_error(exc: Exception) -> XBridgeError:
    status_code = getattr(exc, "status", None) or getattr(exc, "status_code", None)
    msg = str(exc)
    lower = msg.lower()
    if status_code in (401, 403) or any(
        k in lower for k in ("unauthorized", "could not authenticate", "invalid or expired", "account is locked")
    ):
        return XBridgeError(HTTPStatus.UNAUTHORIZED, f"X authentication failed: {msg}")
    if status_code == 429 or "rate limit" in lower or "too many requests" in lower:
        return XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, f"X rate limited: {msg}")
    if status_code == 404 or "not found" in lower or "doesn't exist" in lower:
        return XBridgeError(HTTPStatus.NOT_FOUND, f"X resource not found: {msg}")
    return XBridgeError(HTTPStatus.BAD_GATEWAY, f"X upstream error: {msg}")


def _tweet_from_twikit(raw: Any) -> TweetItem:
    tweet_id = str(getattr(raw, "id", "") or "").strip()
    user = getattr(raw, "user", None)
    handle = str(getattr(user, "screen_name", "") or "unknown").strip()
    name = str(getattr(user, "name", "") or handle).strip()
    text = str(getattr(raw, "full_text", None) or getattr(raw, "text", None) or "").strip()
    created_at = parse_x_datetime(getattr(raw, "created_at_datetime", None) or getattr(raw, "created_at", None))
    url = f"https://x.com/{handle}/status/{tweet_id}" if tweet_id else f"https://x.com/{handle}"

    media_urls: list[str] = []
    for media in getattr(raw, "media", None) or ():
        media_url = getattr(media, "media_url", None) or getattr(media, "media_url_https", None)
        if isinstance(media_url, str) and media_url.startswith(("http://", "https://")):
            media_urls.append(media_url)

    quoted = getattr(raw, "quote", None)
    quoted_author = ""
    quoted_text = ""
    quoted_url = ""
    if quoted is not None:
        q_user = getattr(quoted, "user", None)
        quoted_author = str(getattr(q_user, "screen_name", "") or "").strip()
        quoted_text = str(getattr(quoted, "full_text", None) or getattr(quoted, "text", None) or "").strip()
        q_id = str(getattr(quoted, "id", "") or "").strip()
        if quoted_author and q_id:
            quoted_url = f"https://x.com/{quoted_author}/status/{q_id}"

    return TweetItem(
        tweet_id=tweet_id,
        author_name=name,
        author_handle=handle,
        text=text,
        created_at=created_at,
        url=url,
        media_urls=tuple(media_urls),
        quoted_author=quoted_author,
        quoted_text=quoted_text,
        quoted_url=quoted_url,
    )


class TwikitBackend:
    """Thin adapter around unclecode/twikit (maintained 2026 fork of d60/twikit)."""

    def __init__(self, cookies: dict[str, str], locale: str = "en-US"):
        self._cookies = dict(cookies)
        self._locale = locale
        self._client: Any = None
        self._init_lock = asyncio.Lock()

    async def _ensure_client(self) -> Any:
        if not self._cookies.get("auth_token"):
            raise XBridgeError(HTTPStatus.UNAUTHORIZED, "missing X auth_token cookie")
        async with self._init_lock:
            if self._client is not None:
                return self._client
            try:
                from twikit import Client  # type: ignore[import-not-found]
            except ImportError as exc:
                raise XBridgeError(HTTPStatus.BAD_GATEWAY, f"twikit is not installed: {exc}") from exc
            client = Client(self._locale)
            client.set_cookies(self._cookies)
            self._client = client
            return client

    async def is_connected(self) -> bool:
        return bool(self._cookies.get("auth_token"))

    async def get_home_latest(self, count: int) -> list[TweetItem]:
        client = await self._ensure_client()
        try:
            tweets = await client.get_latest_timeline(count=count)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return [_tweet_from_twikit(t) for t in tweets]

    async def get_user_tweets(self, handle: str, count: int) -> tuple[XUserRef, list[TweetItem]]:
        client = await self._ensure_client()
        try:
            user = await client.get_user_by_screen_name(handle)
            tweets = await user.get_tweets("Tweets", count=count)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        ref = XUserRef(user_id=str(user.id), handle=str(user.screen_name), name=str(getattr(user, "name", "") or ""))
        return ref, [_tweet_from_twikit(t) for t in tweets]

    async def get_list_tweets(self, list_id: str, count: int) -> list[TweetItem]:
        client = await self._ensure_client()
        try:
            tweets = await client.get_list_tweets(list_id, count=count)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return [_tweet_from_twikit(t) for t in tweets]

    async def _resolve_user(self, handle: str) -> XUserRef:
        client = await self._ensure_client()
        try:
            user = await client.get_user_by_screen_name(handle)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return XUserRef(user_id=str(user.id), handle=str(user.screen_name), name=str(getattr(user, "name", "") or ""))

    async def follow_user(self, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self._resolve_user(handle)
        try:
            await client.follow_user(ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def unfollow_user(self, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self._resolve_user(handle)
        try:
            await client.unfollow_user(ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def add_list_member(self, list_id: str, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self._resolve_user(handle)
        try:
            await client.add_list_member(list_id, ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def remove_list_member(self, list_id: str, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self._resolve_user(handle)
        try:
            await client.remove_list_member(list_id, ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref


@dataclass
class _CacheEntry:
    xml: str
    expires_at: float


@dataclass
class _WriteGuard:
    cooldown_seconds: float = DEFAULT_WRITE_COOLDOWN_SECONDS
    daily_follow_limit: int = DEFAULT_DAILY_FOLLOW_LIMIT
    daily_unfollow_limit: int = DEFAULT_DAILY_UNFOLLOW_LIMIT
    clock: Callable[[], float] = time.monotonic
    now_utc: Callable[[], datetime] = lambda: datetime.now(timezone.utc)
    _lock: asyncio.Lock = field(default_factory=asyncio.Lock)
    _last_write_at: float = 0.0
    _day_key: str = ""
    _counts: dict[str, int] = field(default_factory=dict)

    def _roll_day(self) -> None:
        today = self.now_utc().strftime("%Y-%m-%d")
        if today != self._day_key:
            self._day_key = today
            self._counts.clear()

    async def run(self, action: str, fn: Callable[[], Awaitable[XUserRef]]) -> tuple[XUserRef, int]:
        async with self._lock:
            self._roll_day()
            limit = self.daily_follow_limit if action == "follow" else self.daily_unfollow_limit if action == "unfollow" else 100
            used = self._counts.get(action, 0)
            if used >= limit:
                raise XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, f"daily {action} limit reached ({used}/{limit})")
            now_mono = self.clock()
            if self._last_write_at > 0 and (now_mono - self._last_write_at) < self.cooldown_seconds:
                remaining = self.cooldown_seconds - (now_mono - self._last_write_at)
                raise XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, f"write cooldown active, retry in {remaining:.1f}s")
            ref = await fn()
            self._last_write_at = self.clock()
            self._counts[action] = used + 1
            return ref, max(0, limit - self._counts[action])


def normalize_handle(raw: str) -> str:
    handle = str(raw or "").strip().lstrip("@").lower()
    if not HANDLE_PATTERN.match(handle):
        raise XBridgeError(HTTPStatus.BAD_REQUEST, "invalid X handle")
    return handle


def normalize_list_id(raw: str) -> str:
    list_id = str(raw or "").strip()
    if not LIST_ID_PATTERN.match(list_id):
        raise XBridgeError(HTTPStatus.BAD_REQUEST, "invalid X list_id")
    return list_id


def create_app(
    backend: XBackend,
    *,
    cache_ttl_seconds: float = DEFAULT_CACHE_TTL_SECONDS,
    write_cooldown_seconds: float = DEFAULT_WRITE_COOLDOWN_SECONDS,
    daily_follow_limit: int = DEFAULT_DAILY_FOLLOW_LIMIT,
    daily_unfollow_limit: int = DEFAULT_DAILY_UNFOLLOW_LIMIT,
    feed_count: int = DEFAULT_FEED_COUNT,
    clock: Callable[[], float] = time.monotonic,
    now_utc: Callable[[], datetime] = lambda: datetime.now(timezone.utc),
) -> web.Application:
    cache: dict[str, _CacheEntry] = {}
    inflight: dict[str, asyncio.Lock] = {}
    write_guard = _WriteGuard(
        cooldown_seconds=write_cooldown_seconds,
        daily_follow_limit=daily_follow_limit,
        daily_unfollow_limit=daily_unfollow_limit,
        clock=clock,
        now_utc=now_utc,
    )

    async def cached_rss(key: str, builder: Callable[[], Awaitable[str]]) -> web.Response:
        now_mono = clock()
        entry = cache.get(key)
        if entry and entry.expires_at > now_mono:
            return web.Response(text=entry.xml, content_type="application/rss+xml", charset="utf-8", headers={"Cache-Control": "no-store"})
        lock = inflight.setdefault(key, asyncio.Lock())
        async with lock:
            now_mono = clock()
            entry = cache.get(key)
            if entry and entry.expires_at > now_mono:
                return web.Response(text=entry.xml, content_type="application/rss+xml", charset="utf-8", headers={"Cache-Control": "no-store"})
            xml = await builder()
            if cache_ttl_seconds > 0:
                cache[key] = _CacheEntry(xml=xml, expires_at=clock() + cache_ttl_seconds)
            return web.Response(text=xml, content_type="application/rss+xml", charset="utf-8", headers={"Cache-Control": "no-store"})

    @web.middleware
    async def error_middleware(request: web.Request, handler: Callable[[web.Request], Awaitable[web.StreamResponse]]) -> web.StreamResponse:
        try:
            return await handler(request)
        except XBridgeError as exc:
            return web.json_response({"ok": False, "error": exc.message}, status=exc.status, headers={"Cache-Control": "no-store"})
        except json.JSONDecodeError:
            return web.json_response({"ok": False, "error": "invalid json body"}, status=HTTPStatus.BAD_REQUEST, headers={"Cache-Control": "no-store"})
        except web.HTTPException:
            raise
        except Exception as exc:
            logger.exception("unhandled bridge error: %s", exc)
            return web.json_response({"ok": False, "error": "internal bridge error"}, status=HTTPStatus.BAD_GATEWAY, headers={"Cache-Control": "no-store"})

    async def healthz(_: web.Request) -> web.Response:
        return web.json_response({"ok": True}, headers={"Cache-Control": "no-store"})

    async def status(_: web.Request) -> web.Response:
        connected = await backend.is_connected()
        return web.json_response({"connected": connected, "mode": "twikit"}, headers={"Cache-Control": "no-store"})

    async def home_latest(_: web.Request) -> web.Response:
        async def build() -> str:
            items = await backend.get_home_latest(feed_count)
            return render_rss_xml(
                title="X Following (Latest)",
                link="https://x.com/home",
                description="Latest posts from followed X accounts",
                items=items,
                now=now_utc(),
            )
        return await cached_rss("home_latest", build)

    async def user_feed(request: web.Request) -> web.Response:
        handle = normalize_handle(request.match_info["handle"])
        async def build() -> str:
            ref, items = await backend.get_user_tweets(handle, feed_count)
            display = f"{ref.name} (@{ref.handle})" if ref.name else f"@{ref.handle}"
            return render_rss_xml(
                title=f"X - {display}",
                link=f"https://x.com/{ref.handle}",
                description=f"Latest posts from @{ref.handle} on X",
                items=items,
                now=now_utc(),
            )
        return await cached_rss(f"user:{handle}", build)

    async def list_feed(request: web.Request) -> web.Response:
        list_id = normalize_list_id(request.match_info["list_id"])
        async def build() -> str:
            items = await backend.get_list_tweets(list_id, feed_count)
            return render_rss_xml(
                title=f"X List #{list_id}",
                link=f"https://x.com/i/lists/{list_id}",
                description=f"Latest posts from X List {list_id}",
                items=items,
                now=now_utc(),
            )
        return await cached_rss(f"list:{list_id}", build)

    async def follow_user(request: web.Request) -> web.Response:
        body = await request.json()
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("follow", lambda: backend.follow_user(handle))
        cache.pop("home_latest", None)
        return web.json_response(
            {"ok": True, "action": "follow", "handle": ref.handle, "user_id": ref.user_id, "following": True, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def unfollow_user(request: web.Request) -> web.Response:
        body = await request.json()
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("unfollow", lambda: backend.unfollow_user(handle))
        cache.pop("home_latest", None)
        return web.json_response(
            {"ok": True, "action": "unfollow", "handle": ref.handle, "user_id": ref.user_id, "following": False, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def list_add(request: web.Request) -> web.Response:
        body = await request.json()
        list_id = normalize_list_id(body.get("list_id", ""))
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("list_add", lambda: backend.add_list_member(list_id, handle))
        cache.pop(f"list:{list_id}", None)
        return web.json_response(
            {"ok": True, "action": "list_add", "list_id": list_id, "handle": ref.handle, "user_id": ref.user_id, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def list_remove(request: web.Request) -> web.Response:
        body = await request.json()
        list_id = normalize_list_id(body.get("list_id", ""))
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("list_remove", lambda: backend.remove_list_member(list_id, handle))
        cache.pop(f"list:{list_id}", None)
        return web.json_response(
            {"ok": True, "action": "list_remove", "list_id": list_id, "handle": ref.handle, "user_id": ref.user_id, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    app = web.Application(middlewares=[error_middleware])
    app.router.add_get("/healthz", healthz)
    app.router.add_get("/status", status)
    app.router.add_get("/twitter/home_latest", home_latest)
    app.router.add_get("/twitter/user/{handle}", user_feed)
    app.router.add_get("/twitter/list/{list_id}", list_feed)
    app.router.add_post("/x/follow", follow_user)
    app.router.add_post("/x/unfollow", unfollow_user)
    app.router.add_post("/x/list/add", list_add)
    app.router.add_post("/x/list/remove", list_remove)
    return app


def main() -> None:
    logging.basicConfig(level=os.environ.get("LOG_LEVEL", "INFO").upper())
    cookies = parse_cookies_source(
        cookies_file=os.environ.get("X_COOKIES_FILE", ""),
        cookies_json=os.environ.get("X_COOKIES_JSON", ""),
        auth_token=os.environ.get("X_AUTH_TOKEN", ""),
        ct0=os.environ.get("X_CT0", ""),
    )
    backend = TwikitBackend(cookies=cookies, locale=os.environ.get("X_LOCALE", "en-US"))
    app = create_app(
        backend,
        cache_ttl_seconds=float(os.environ.get("X_CACHE_TTL_SECONDS", str(DEFAULT_CACHE_TTL_SECONDS))),
        write_cooldown_seconds=float(os.environ.get("X_WRITE_COOLDOWN_SECONDS", str(DEFAULT_WRITE_COOLDOWN_SECONDS))),
        daily_follow_limit=int(os.environ.get("X_DAILY_FOLLOW_LIMIT", str(DEFAULT_DAILY_FOLLOW_LIMIT))),
        daily_unfollow_limit=int(os.environ.get("X_DAILY_UNFOLLOW_LIMIT", str(DEFAULT_DAILY_UNFOLLOW_LIMIT))),
        feed_count=int(os.environ.get("X_FEED_COUNT", str(DEFAULT_FEED_COUNT))),
    )
    port = int(os.environ.get("PORT", str(DEFAULT_PORT)))
    web.run_app(app, host="0.0.0.0", port=port)


if __name__ == "__main__":
    main()
