-- 为 Keenable 正文补全扫描未富化条目添加部分索引，避免高频轮询全表扫描 items。
CREATE INDEX IF NOT EXISTS idx_items_keenable_enrichment_pending
    ON items (source_id, fetched_at DESC, id DESC)
    WHERE keenable_enriched_at IS NULL;
