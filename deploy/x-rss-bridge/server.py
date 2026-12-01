from __future__ import annotations

import asyncio
import email.utils
import hmac
import html
import json
import logging
import os
import re
import sqlite3
import time
from collections import OrderedDict
from dataclasses import dataclass, field
from datetime import datetime, timezone
from http import HTTPStatus
from pathlib import Path
from typing import Any, Awaitable, Callable
from xml.sax.saxutils import escape

from aiohttp import web
from cryptography.fernet import Fernet
from twikit import Client
from twikit.errors import AccountLocked, AccountSuspended, Forbidden, NotFound, TooManyRequests, Unauthorized, UserNotFound, UserUnavailable

HANDLE_PATTERN = re.compile(r"^[A-Za-z0-9_]{1,15}$")
LIST_ID_PATTERN = re.compile(r"^[0-9]{1,24}$")
INVALID_XML_CHARACTERS = re.compile(r"[^\x09\x0A\x0D\x20-\uD7FF\uE000-\uFFFD\U00010000-\U0010FFFF]")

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


def xml_escape(value: str) -> str:
    return escape(INVALID_XML_CHARACTERS.sub("", value))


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
    if isinstance(exc, XBridgeError):
        return exc
    if isinstance(exc, (Unauthorized, AccountLocked, AccountSuspended)):
        return XBridgeError(HTTPStatus.UNAUTHORIZED, "X authentication failed")
    if isinstance(exc, Forbidden):
        return XBridgeError(HTTPStatus.FORBIDDEN, "X denied access")
    if isinstance(exc, TooManyRequests):
        return XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, "X rate limited")
    if isinstance(exc, (NotFound, UserNotFound, UserUnavailable)):
        return XBridgeError(HTTPStatus.NOT_FOUND, "X resource not found")
    return XBridgeError(HTTPStatus.BAD_GATEWAY, "X upstream request failed")


def _tweet_from_twikit(raw: Any) -> TweetItem:
    tweet_id = str(getattr(raw, "id", "") or "").strip()
    user = getattr(raw, "user", None)
    handle = str(getattr(user, "screen_name", "") or "unknown").strip()
    name = str(getattr(user, "name", "") or handle).strip()
    text = str(getattr(raw, "full_text", None) or getattr(raw, "text", None) or "").strip()
    created_at = parse_x_datetime(getattr(raw, "created_at_datetime", None) or getattr(raw, "created_at", None))
    url = f"https://x.com/i/web/status/{tweet_id}"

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


async def collect_posts(page: Any, after: int) -> list[TweetItem]:
    posts: dict[str, TweetItem] = {}
    cursors: set[str] = set()
    reached = False
    while True:
        has_newer = False
        for tweet in page:
            item = _tweet_from_twikit(tweet)
            if not LIST_ID_PATTERN.fullmatch(item.tweet_id):
                raise XBridgeError(HTTPStatus.BAD_GATEWAY, "X returned an invalid post ID")
            if int(item.tweet_id) <= after:
                reached = True
            else:
                has_newer = True
                posts[item.tweet_id] = item
        if not after or (cursors and reached and not has_newer and (page or not page.next_cursor)):
            return list(posts.values())
        if not page.next_cursor:
            if reached or not posts:
                return list(posts.values())
            raise XBridgeError(HTTPStatus.BAD_GATEWAY, "X pagination did not reach the saved checkpoint")
        if len(cursors) >= 49 or page.next_cursor in cursors:
            raise XBridgeError(HTTPStatus.BAD_GATEWAY, "X pagination did not reach the saved checkpoint")
        cursors.add(page.next_cursor)
        page = await page.next()


class TwikitBackend:
    def __init__(self, cookies: dict[str, str], locale: str = "en-US", state: sqlite3.Connection | None = None, cipher: Fernet | None = None):
        self._cookies = dict(cookies)
        self._locale = locale
        self._client: Client | None = None
        self._state = state
        self._cipher = cipher
        self._identity: XUserRef | None = None
        self._verified_until = 0.0
        self._account_id = ""
        if state is not None and cipher is not None:
            state.execute("CREATE TABLE IF NOT EXISTS credentials (id INTEGER PRIMARY KEY, account_id TEXT NOT NULL, ciphertext BLOB NOT NULL)")
            saved = state.execute("SELECT account_id, ciphertext FROM credentials WHERE id = 1").fetchone()
            if saved:
                self._account_id, ciphertext = saved
                self._cookies = json.loads(cipher.decrypt(ciphertext))

    def _new_client(self, cookies: dict[str, str]) -> Client:
        if not all(valid_cookie(cookies.get(name)) for name in ("auth_token", "ct0")):
            raise XBridgeError(HTTPStatus.UNAUTHORIZED, "X credentials are missing")
        client = Client(self._locale, timeout=10.0)
        client.set_cookies(cookies)
        return client

    async def _ensure_client(self) -> Client:
        if self._client is None:
            self._client = self._new_client(self._cookies)
        return self._client

    async def _verify(self, client: Client) -> XUserRef:
        settings, _ = await client.v11.settings()
        user = await client.get_user_by_screen_name(settings["screen_name"])
        return XUserRef(str(user.id), user.screen_name, user.name)

    def _save(self, cookies: dict[str, str], identity: XUserRef) -> None:
        if self._account_id and self._account_id != identity.user_id:
            raise XBridgeError(HTTPStatus.CONFLICT, "X credentials belong to a different account")
        if self._state is not None and self._cipher is not None:
            with self._state:
                self._state.execute(
                    "INSERT INTO credentials VALUES (1, ?, ?) ON CONFLICT(id) DO UPDATE SET ciphertext = excluded.ciphertext",
                    (identity.user_id, self._cipher.encrypt(json.dumps(cookies).encode())),
                )
        self._account_id = identity.user_id
        self._cookies = cookies

    async def connection(self) -> XUserRef | None:
        if time.monotonic() < self._verified_until:
            return self._identity
        try:
            client = await self._ensure_client()
            identity = await self._verify(client)
            if not self._account_id:
                self._save(self._cookies, identity)
            elif identity.user_id != self._account_id:
                raise XBridgeError(HTTPStatus.CONFLICT, "X credentials belong to a different account")
        except Exception as exc:
            classified = _classify_twikit_error(exc)
            if classified.status not in (HTTPStatus.UNAUTHORIZED, HTTPStatus.FORBIDDEN):
                raise classified from exc
            identity = None
        self._identity = identity
        self._verified_until = time.monotonic() + 60
        return identity

    async def replace_credentials(self, cookies: dict[str, str]) -> XUserRef:
        if self._cookies.get("auth_token") and not self._account_id:
            await self.connection()
        client = self._new_client(cookies)
        try:
            identity = await self._verify(client)
            self._save(cookies, identity)
        finally:
            await client.http.aclose()
        if self._client is not None:
            await self._client.http.aclose()
        self._client = None
        self._identity = identity
        self._verified_until = time.monotonic() + 60
        return identity

    def invalidate_status(self) -> None:
        self._verified_until = 0

    async def get_home_latest(self, count: int, after: int = 0) -> list[TweetItem]:
        client = await self._ensure_client()
        try:
            return await collect_posts(await client.get_latest_timeline(count=count), after)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc

    async def get_user_tweets(self, handle: str, count: int, after: int = 0) -> tuple[XUserRef, list[TweetItem]]:
        client = await self._ensure_client()
        try:
            user = await client.get_user_by_screen_name(handle)
            tweets = await collect_posts(await user.get_tweets("Tweets", count=count), after)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        ref = XUserRef(user_id=str(user.id), handle=str(user.screen_name), name=str(getattr(user, "name", "") or ""))
        return ref, tweets

    async def get_list_tweets(self, list_id: str, count: int, after: int = 0) -> list[TweetItem]:
        client = await self._ensure_client()
        try:
            return await collect_posts(await client.get_list_tweets(list_id, count=count), after)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc

    async def resolve_user(self, handle: str) -> XUserRef:
        client = await self._ensure_client()
        try:
            user = await client.get_user_by_screen_name(handle)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return XUserRef(user_id=str(user.id), handle=str(user.screen_name), name=str(getattr(user, "name", "") or ""))

    async def follow_user(self, handle: str, target_id: str = "") -> XUserRef:
        client = await self._ensure_client()
        ref = await self.resolve_user(handle)
        if target_id and ref.user_id != target_id:
            raise XBridgeError(HTTPStatus.CONFLICT, "X target changed after approval")
        try:
            await client.follow_user(ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def unfollow_user(self, handle: str, target_id: str = "") -> XUserRef:
        client = await self._ensure_client()
        ref = await self.resolve_user(handle)
        if target_id and ref.user_id != target_id:
            raise XBridgeError(HTTPStatus.CONFLICT, "X target changed after approval")
        try:
            await client.unfollow_user(ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def add_list_member(self, list_id: str, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self.resolve_user(handle)
        try:
            await client.add_list_member(list_id, ref.user_id)
        except Exception as exc:
            raise _classify_twikit_error(exc) from exc
        return ref

    async def remove_list_member(self, list_id: str, handle: str) -> XUserRef:
        client = await self._ensure_client()
        ref = await self.resolve_user(handle)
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
    state: sqlite3.Connection | None = None
    _lock: asyncio.Lock = field(default_factory=asyncio.Lock)
    _last_write_at: float = 0.0
    _day_key: str = ""
    _counts: dict[str, int] = field(default_factory=dict)

    def __post_init__(self) -> None:
        if self.state is not None:
            self.state.execute("CREATE TABLE IF NOT EXISTS write_quota (action TEXT PRIMARY KEY, day TEXT NOT NULL, used INTEGER NOT NULL, attempted_at REAL NOT NULL)")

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
            now_wall = self.now_utc().timestamp()
            if self.state is not None:
                row = self.state.execute("SELECT day, used FROM write_quota WHERE action = ?", (action,)).fetchone()
                used = row[1] if row and row[0] == self._day_key else 0
                last_attempt = self.state.execute("SELECT COALESCE(MAX(attempted_at), 0) FROM write_quota").fetchone()[0]
                if now_wall - last_attempt < self.cooldown_seconds:
                    raise XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, "write cooldown active")
            if used >= limit:
                raise XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, f"daily {action} limit reached ({used}/{limit})")
            now_mono = self.clock()
            if self._last_write_at > 0 and (now_mono - self._last_write_at) < self.cooldown_seconds:
                remaining = self.cooldown_seconds - (now_mono - self._last_write_at)
                raise XBridgeError(HTTPStatus.TOO_MANY_REQUESTS, f"write cooldown active, retry in {remaining:.1f}s")
            self._counts[action] = used + 1
            self._last_write_at = now_mono
            if self.state is not None:
                with self.state:
                    self.state.execute(
                        "INSERT INTO write_quota VALUES (?, ?, ?, ?) ON CONFLICT(action) DO UPDATE SET day = excluded.day, used = excluded.used, attempted_at = excluded.attempted_at",
                        (action, self._day_key, used + 1, now_wall),
                    )
            return await fn(), limit - used - 1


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


def valid_cookie(value: Any) -> bool:
    return isinstance(value, str) and bool(re.fullmatch(r"[A-Za-z0-9._%+=~/-]{1,512}", value))


async def request_object(request: web.Request) -> dict[str, Any]:
    value = await request.json()
    if not isinstance(value, dict):
        raise XBridgeError(HTTPStatus.BAD_REQUEST, "expected a JSON object")
    return value


def create_app(
    backend: TwikitBackend,
    *,
    read_token: str,
    write_token: str,
    state: sqlite3.Connection | None = None,
    cache_ttl_seconds: float = DEFAULT_CACHE_TTL_SECONDS,
    write_cooldown_seconds: float = DEFAULT_WRITE_COOLDOWN_SECONDS,
    daily_follow_limit: int = DEFAULT_DAILY_FOLLOW_LIMIT,
    daily_unfollow_limit: int = DEFAULT_DAILY_UNFOLLOW_LIMIT,
    feed_count: int = DEFAULT_FEED_COUNT,
    clock: Callable[[], float] = time.monotonic,
    now_utc: Callable[[], datetime] = lambda: datetime.now(timezone.utc),
) -> web.Application:
    if not all(valid_cookie(token) and len(token) >= 32 for token in (read_token, write_token)) or read_token == write_token:
        raise ValueError("X Bridge requires distinct read and write tokens")
    if not 1 <= feed_count <= 100 or not 0 <= cache_ttl_seconds <= 300 or not 10 <= write_cooldown_seconds <= 3600:
        raise ValueError("X Bridge limits or intervals are invalid")
    cache: OrderedDict[tuple[str, int], _CacheEntry] = OrderedDict()
    operation_lock = asyncio.Lock()
    write_guard = _WriteGuard(
        cooldown_seconds=write_cooldown_seconds,
        daily_follow_limit=daily_follow_limit,
        daily_unfollow_limit=daily_unfollow_limit,
        clock=clock,
        now_utc=now_utc,
        state=state,
    )

    async def cached_rss(key: str, request: web.Request, builder: Callable[[int], Awaitable[str]]) -> web.Response:
        after = int(normalize_list_id(request.query.get("after", "0")))
        cache_key = (key, after)
        entry = cache.pop(cache_key, None)
        if entry and entry.expires_at > clock():
            xml = entry.xml
            cache[cache_key] = entry
        else:
            xml = await builder(after)
            if cache_ttl_seconds > 0:
                cache[cache_key] = _CacheEntry(xml=xml, expires_at=clock() + cache_ttl_seconds)
                if len(cache) > 32:
                    cache.popitem(last=False)
        return web.Response(text=xml, content_type="application/rss+xml", charset="utf-8", headers={"Cache-Control": "no-store"})

    @web.middleware
    async def error_middleware(request: web.Request, handler: Callable[[web.Request], Awaitable[web.StreamResponse]]) -> web.StreamResponse:
        try:
            if request.path == "/healthz":
                return await handler(request)
            expected = read_token if request.method in ("GET", "HEAD") else write_token
            supplied = request.headers.get("Authorization", "").encode()
            if not hmac.compare_digest(supplied, f"Bearer {expected}".encode()):
                raise XBridgeError(HTTPStatus.UNAUTHORIZED, "bridge authorization required")
            async with asyncio.timeout(35), operation_lock:
                if request.path not in ("/status", "/credentials"):
                    identity = await backend.connection()
                    if identity is None:
                        raise XBridgeError(HTTPStatus.UNAUTHORIZED, "X credentials are not connected")
                    request["x_account_id"] = identity.user_id
                return await handler(request)
        except XBridgeError as exc:
            if exc.status == HTTPStatus.UNAUTHORIZED and exc.message != "bridge authorization required":
                backend.invalidate_status()
                cache.clear()
            return web.json_response({"ok": False, "error": exc.message}, status=exc.status, headers={"Cache-Control": "no-store"})
        except json.JSONDecodeError:
            return web.json_response({"ok": False, "error": "invalid json body"}, status=HTTPStatus.BAD_REQUEST, headers={"Cache-Control": "no-store"})
        except web.HTTPException:
            raise
        except Exception as exc:
            classified = _classify_twikit_error(exc)
            logger.warning("X Bridge 请求失败，异常类型为 %s", type(exc).__name__)
            return web.json_response({"ok": False, "error": classified.message}, status=classified.status, headers={"Cache-Control": "no-store"})

    async def healthz(_: web.Request) -> web.Response:
        return web.json_response({"ok": True}, headers={"Cache-Control": "no-store"})

    async def status(_: web.Request) -> web.Response:
        identity = await backend.connection()
        return web.json_response({"connected": identity is not None, "handle": identity.handle if identity else ""}, headers={"Cache-Control": "no-store"})

    async def credentials(request: web.Request) -> web.Response:
        body = await request_object(request)
        if not all(valid_cookie(body.get(name)) for name in ("auth_token", "ct0")):
            raise XBridgeError(HTTPStatus.BAD_REQUEST, "auth_token and ct0 are required")
        identity = await backend.replace_credentials({name: body[name] for name in ("auth_token", "ct0")})
        cache.clear()
        return web.json_response({"connected": True, "handle": identity.handle}, headers={"Cache-Control": "no-store"})

    async def resolve_user(request: web.Request) -> web.Response:
        ref = await backend.resolve_user(normalize_handle(request.match_info["handle"]))
        return web.json_response({"user_id": ref.user_id, "handle": ref.handle, "account_id": request["x_account_id"]}, headers={"Cache-Control": "no-store"})

    async def home_latest(request: web.Request) -> web.Response:
        async def build(after: int) -> str:
            items = await backend.get_home_latest(feed_count, after)
            return render_rss_xml(
                title="X Following (Latest)",
                link="https://x.com/home",
                description="Latest posts from followed X accounts",
                items=items,
                now=now_utc(),
            )
        return await cached_rss("home_latest", request, build)

    async def user_feed(request: web.Request) -> web.Response:
        handle = normalize_handle(request.match_info["handle"])
        async def build(after: int) -> str:
            ref, items = await backend.get_user_tweets(handle, feed_count, after)
            display = f"{ref.name} (@{ref.handle})" if ref.name else f"@{ref.handle}"
            return render_rss_xml(
                title=f"X - {display}",
                link=f"https://x.com/{ref.handle}",
                description=f"Latest posts from @{ref.handle} on X",
                items=items,
                now=now_utc(),
            )
        return await cached_rss(f"user:{handle}", request, build)

    async def list_feed(request: web.Request) -> web.Response:
        list_id = normalize_list_id(request.match_info["list_id"])
        async def build(after: int) -> str:
            items = await backend.get_list_tweets(list_id, feed_count, after)
            return render_rss_xml(
                title=f"X List #{list_id}",
                link=f"https://x.com/i/lists/{list_id}",
                description=f"Latest posts from X List {list_id}",
                items=items,
                now=now_utc(),
            )
        return await cached_rss(f"list:{list_id}", request, build)

    async def follow_user(request: web.Request) -> web.Response:
        body = await request_object(request)
        if "account_id" in body and body["account_id"] != request["x_account_id"]:
            raise XBridgeError(HTTPStatus.CONFLICT, "X account changed after approval")
        handle = normalize_handle(body.get("handle", ""))
        target = normalize_list_id(body["target_id"]) if "target_id" in body else ""
        ref, remaining = await write_guard.run("follow", lambda: backend.follow_user(handle, target))
        cache.clear()
        return web.json_response(
            {"ok": True, "action": "follow", "handle": ref.handle, "user_id": ref.user_id, "following": True, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def unfollow_user(request: web.Request) -> web.Response:
        body = await request_object(request)
        if "account_id" in body and body["account_id"] != request["x_account_id"]:
            raise XBridgeError(HTTPStatus.CONFLICT, "X account changed after approval")
        handle = normalize_handle(body.get("handle", ""))
        target = normalize_list_id(body["target_id"]) if "target_id" in body else ""
        ref, remaining = await write_guard.run("unfollow", lambda: backend.unfollow_user(handle, target))
        cache.clear()
        return web.json_response(
            {"ok": True, "action": "unfollow", "handle": ref.handle, "user_id": ref.user_id, "following": False, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def list_add(request: web.Request) -> web.Response:
        body = await request_object(request)
        list_id = normalize_list_id(body.get("list_id", ""))
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("list_add", lambda: backend.add_list_member(list_id, handle))
        cache.clear()
        return web.json_response(
            {"ok": True, "action": "list_add", "list_id": list_id, "handle": ref.handle, "user_id": ref.user_id, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    async def list_remove(request: web.Request) -> web.Response:
        body = await request_object(request)
        list_id = normalize_list_id(body.get("list_id", ""))
        handle = normalize_handle(body.get("handle", ""))
        ref, remaining = await write_guard.run("list_remove", lambda: backend.remove_list_member(list_id, handle))
        cache.clear()
        return web.json_response(
            {"ok": True, "action": "list_remove", "list_id": list_id, "handle": ref.handle, "user_id": ref.user_id, "daily_remaining": remaining},
            headers={"Cache-Control": "no-store"},
        )

    app = web.Application(middlewares=[error_middleware], client_max_size=4096)
    app.router.add_get("/healthz", healthz)
    app.router.add_get("/status", status)
    app.router.add_put("/credentials", credentials)
    app.router.add_get("/x/user/{handle}", resolve_user)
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
    cipher = Fernet(os.environ["X_BRIDGE_STATE_KEY"].encode())
    state = sqlite3.connect(os.environ["X_BRIDGE_STATE_DB"])
    backend = TwikitBackend(cookies=cookies, locale=os.environ.get("X_LOCALE", "en-US"), state=state, cipher=cipher)
    app = create_app(
        backend,
        read_token=os.environ["X_BRIDGE_READ_TOKEN"],
        write_token=os.environ["X_BRIDGE_WRITE_TOKEN"],
        state=state,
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
