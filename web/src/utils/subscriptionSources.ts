import type { Source, SourceCatalogEntry } from '@/api/feed'

export type SubscriptionSourceRow = {
  key: string
  isCustom: boolean
  entry?: SourceCatalogEntry
  source?: Source
  name: string
  category: string
  feedUrl: string
  normalizedUrl: string
  tags: string[]
  status: 'active' | 'inactive'
  healthStatus: SourceCatalogEntry['health_status']
  openID: number
  openKind: 'subscriptions' | 'recommendations'
  sourceID: number
  fetchIntervalSeconds: number
  canConfigureInterval: boolean
}

export const fetchIntervalOptions = [300, 900, 3600] as const

function sourceHealth(source?: Source): SourceCatalogEntry['health_status'] {
  if (!source) return 'unknown'
  if (source.last_fetch_status === 'success') return 'healthy'
  if (source.last_fetch_status === 'failed') return 'unreachable'
  return 'unknown'
}

export function buildSubscriptionRows(
  catalog: SourceCatalogEntry[],
  sources: Source[],
  knownCatalogUrls: Set<string>,
): SubscriptionSourceRow[] {
  const sourceByNormalizedUrl = new Map<string, Source>()
  for (const source of sources) {
    sourceByNormalizedUrl.set(source.normalized_url, source)
  }

  const rows: SubscriptionSourceRow[] = []
  const catalogUrls = new Set(knownCatalogUrls)
  for (const entry of catalog) {
    catalogUrls.add(entry.normalized_url)
    const source = sourceByNormalizedUrl.get(entry.normalized_url)
    const status = (source?.status ?? entry.source_status) === 'active' ? 'active' : 'inactive'
    const sourceID = source?.id ?? entry.source_id ?? 0
    const subscribed = status === 'active' && Boolean(source || entry.source_id)
    rows.push({
      key: `catalog:${entry.id}`,
      isCustom: false,
      entry,
      source,
      name: entry.name,
      category: entry.category,
      feedUrl: entry.feed_url,
      normalizedUrl: entry.normalized_url,
      tags: entry.tags,
      status,
      healthStatus: entry.health_status,
      openID: subscribed ? source?.id ?? entry.source_id ?? entry.id : entry.id,
      openKind: subscribed ? 'subscriptions' : 'recommendations',
      sourceID,
      fetchIntervalSeconds: source?.fetch_interval_seconds ?? 0,
      canConfigureInterval: sourceID > 0 && (status === 'active' || Boolean(source)),
    })
  }

  const seenCustomUrls = new Set<string>()
  for (const source of sources) {
    if (source.type === 'internal' || catalogUrls.has(source.normalized_url) || seenCustomUrls.has(source.normalized_url)) {
      continue
    }
    seenCustomUrls.add(source.normalized_url)
    rows.push({
      key: `custom:${source.id}`,
      isCustom: true,
      source,
      name: source.name,
      category: source.tags?.[0] ?? '',
      feedUrl: source.url || source.normalized_url,
      normalizedUrl: source.normalized_url,
      tags: source.tags ?? [],
      status: source.status === 'active' ? 'active' : 'inactive',
      healthStatus: sourceHealth(source),
      openID: source.id,
      openKind: 'subscriptions',
      sourceID: source.id,
      fetchIntervalSeconds: source.fetch_interval_seconds,
      canConfigureInterval: source.id > 0,
    })
  }

  return rows
}

export function filterSubscriptionRows(rows: SubscriptionSourceRow[], query: string): SubscriptionSourceRow[] {
  const keyword = query.trim().toLowerCase()
  if (!keyword) return rows
  return rows.filter((row) => {
    if (!row.isCustom) return true
    return [row.name, row.category, row.feedUrl, row.normalizedUrl, ...row.tags]
      .some((value) => value.toLowerCase().includes(keyword))
  })
}

export function formatFetchInterval(seconds: number): string {
  if (seconds === 300) return '5 分钟'
  if (seconds === 900) return '15 分钟'
  if (seconds === 3600) return '1 小时'
  if (seconds < 60) return `${Math.max(1, seconds)} 秒`
  return `${Math.max(1, Math.round(seconds / 60))} 分钟`
}

export function rowIntervalOptions(row: SubscriptionSourceRow): number[] {
  const options: number[] = [...fetchIntervalOptions]
  if (row.fetchIntervalSeconds > 0 && !options.includes(row.fetchIntervalSeconds)) {
    options.push(row.fetchIntervalSeconds)
  }
  return options
}
