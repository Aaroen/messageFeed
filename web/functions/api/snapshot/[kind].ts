interface SnapshotKVNamespace {
  get(key: string): Promise<string | null>
  put(key: string, value: string): Promise<void>
}

interface SnapshotEnv {
  FEED_SNAPSHOT_KV?: SnapshotKVNamespace
  SNAPSHOT_WRITE_TOKEN?: string
}

interface SnapshotRequestContext {
  request: Request
  env: SnapshotEnv
  params: Record<string, string | string[] | undefined>
}

const allowedKinds = new Set(['recommendations', 'subscriptions'])
const maxSnapshotBytes = 2 * 1024 * 1024

function jsonResponse(payload: unknown, status: number, extraHeaders: Record<string, string> = {}) {
  return new Response(JSON.stringify(payload), {
    status,
    headers: {
      'Content-Type': 'application/json; charset=utf-8',
      ...extraHeaders,
    },
  })
}

function resolveKind(params: Record<string, string | string[] | undefined>): string {
  const raw = params.kind
  const value = Array.isArray(raw) ? raw[0] : raw
  return typeof value === 'string' && allowedKinds.has(value) ? value : ''
}

export async function onRequestGet(context: SnapshotRequestContext): Promise<Response> {
  const kind = resolveKind(context.params)
  if (!kind) {
    return jsonResponse({ code: 'invalid_snapshot_kind' }, 404)
  }
  const kv = context.env.FEED_SNAPSHOT_KV
  if (!kv) {
    return jsonResponse({ code: 'snapshot_unavailable' }, 404)
  }
  const raw = await kv.get(kind)
  if (!raw) {
    return jsonResponse({ code: 'snapshot_unavailable' }, 404)
  }
  return new Response(raw, {
    status: 200,
    headers: {
      'Content-Type': 'application/json; charset=utf-8',
      'Cache-Control': 'public, max-age=60, stale-while-revalidate=300',
      'Vary': 'Accept-Encoding',
      'X-Snapshot-Kind': kind,
    },
  })
}

export async function onRequestOptions(): Promise<Response> {
  return new Response(null, {
    status: 204,
    headers: {
      Allow: 'GET, PUT, OPTIONS',
    },
  })
}

export async function onRequestPut(context: SnapshotRequestContext): Promise<Response> {
  const kind = resolveKind(context.params)
  if (!kind) {
    return jsonResponse({ code: 'invalid_snapshot_kind' }, 404)
  }
  const expectedToken = (context.env.SNAPSHOT_WRITE_TOKEN || '').trim()
  if (!expectedToken) {
    return jsonResponse({ code: 'snapshot_write_disabled' }, 503)
  }
  const authHeader = context.request.headers.get('Authorization') || ''
  const token = authHeader.startsWith('Bearer ') ? authHeader.slice(7).trim() : ''
  if (!token || token !== expectedToken) {
    return jsonResponse({ code: 'unauthorized' }, 401)
  }
  const kv = context.env.FEED_SNAPSHOT_KV
  if (!kv) {
    return jsonResponse({ code: 'kv_not_bound' }, 503)
  }
  const body = await context.request.text()
  if (!body || body.length > maxSnapshotBytes) {
    return jsonResponse({ code: 'invalid_payload_size' }, 400)
  }
  let parsed: { items?: unknown[] }
  try {
    parsed = JSON.parse(body) as { items?: unknown[] }
  } catch {
    return jsonResponse({ code: 'invalid_json' }, 400)
  }
  if (!parsed || !Array.isArray(parsed.items)) {
    return jsonResponse({ code: 'missing_items' }, 400)
  }
  await kv.put(kind, body)
  return jsonResponse({ ok: true, kind, count: parsed.items.length }, 200)
}
