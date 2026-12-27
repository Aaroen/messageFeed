package repository

import (
	"context"
	"fmt"
	"errors"
	"messagefeed/internal/domain"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ItemRepository struct {
	db *gorm.DB
}

func NewItemRepository(db *gorm.DB) *ItemRepository {
	return &ItemRepository{db: db}
}

type itemModel struct {
	ID                  int64  `gorm:"primaryKey"`
	SourceID            int64  `gorm:"not null"`
	Title               string `gorm:"not null"`
	URL                 string `gorm:"column:url;not null"`
	NormalizedURL       string `gorm:"not null"`
	RawGUID             string
	ContentHash         string
	Summary             string
	ContentSnippet      string
	Author              string
	PublishedAt         *time.Time
	SourceUpdatedAt     *time.Time
	PublicationVerified bool
	KeenableEnrichedAt  *time.Time
	FetchedAt           time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type itemViewModel struct {
	ID                 int64
	SourceID           int64
	CatalogID          int64
	SourceName         string
	Title              string
	URL                string `gorm:"column:url"`
	NormalizedURL      string
	RawGUID            string
	ContentHash        string
	Summary            string
	ContentSnippet     string
	Author             string
	PublishedAt        *time.Time
	SourceUpdatedAt    *time.Time
	FetchedAt          time.Time
	IsRead             bool
	ReadAt             *time.Time
	IsFavorite         bool
	FavoritedAt        *time.Time
	IsHidden           bool
	HiddenAt           *time.Time
	KeenableEnrichedAt *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

const activeSourceStatusFilter = "sources.status = ?"
const hiddenAgentOperationLogURLPattern = "messagefeed://ai/agent_operation_log/%"
const itemOrderTimeSQL = "COALESCE(items.published_at, items.source_updated_at, items.created_at)"

func (itemModel) TableName() string {
	return "items"
}

func (r *ItemRepository) LatestXPostID(ctx context.Context, userID, sourceID int64) (string, error) {
	var cursor string
	err := r.db.WithContext(ctx).Table("items").
		Select("COALESCE(MAX(LPAD(items.raw_guid, 24, '0')), '')").
		Joins("JOIN sources ON sources.id = items.source_id").
		Where("items.source_id = ? AND sources.user_id = ? AND items.raw_guid ~ '^[0-9]{1,24}$'", sourceID, userID).
		Scan(&cursor).Error
	if err != nil {
		return "", mapRepositoryError(err)
	}
	return strings.TrimLeft(cursor, "0"), nil
}

func (r *ItemRepository) UpsertMany(ctx context.Context, items []domain.Item) (domain.ItemUpsertResult, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.upsert_many", "upsert", "items")
	var opErr error
	defer func() { finish(opErr) }()

	result := domain.ItemUpsertResult{TotalCount: len(items)}
	if len(items) == 0 {
		return result, nil
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cache, loadErr := preloadExistingItems(ctx, tx, items)
		if loadErr != nil {
			return loadErr
		}
		return upsertManyBatched(ctx, tx, items, cache, &result)
	})
	if err != nil {
		opErr = mapRepositoryError(err)
		return domain.ItemUpsertResult{}, opErr
	}
	return result, nil
}

func appendItemUpsertResult(result *domain.ItemUpsertResult, item domain.Item, created bool) {
	if result == nil {
		return
	}
	if created {
		result.CreatedCount++
		result.CreatedItems = append(result.CreatedItems, item)
		return
	}
	result.UpdatedCount++
	result.UpdatedItems = append(result.UpdatedItems, item)
}

func (r *ItemRepository) ListByUser(ctx context.Context, options domain.ItemListOptions) (domain.ItemListResult, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.list_by_user", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	query := itemViewBaseQuery(r.db.WithContext(ctx), options.UserID)
	if options.CatalogOnly {
		query = query.Where("public_catalog.id IS NOT NULL")
	}
	query = applyItemSourceFilters(query, options)
	query = applyItemStateFilters(query, options)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.ItemListResult{}, opErr
	}

	var models []itemViewModel
	if err := query.
		Select(itemViewSelectColumns()).
		Scopes(itemCursorScope(options)).
		Order(itemListOrderClause(options.SortOrder)).
		Limit(options.Limit).
		Offset(options.Offset).
		Scan(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.ItemListResult{}, opErr
	}

	items := make([]domain.Item, 0, len(models))
	for _, model := range models {
		items = append(items, itemViewModelToDomain(model))
	}
	return domain.ItemListResult{
		Items:  items,
		Total:  total,
		Limit:  options.Limit,
		Offset: options.Offset,
	}, nil
}

func (r *ItemRepository) ListPublic(ctx context.Context, options domain.ItemListOptions) (domain.ItemListResult, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.list_public", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	query := itemPublicBaseQuery(r.db.WithContext(ctx))
	query = applyItemSourceFilters(query, options)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.ItemListResult{}, opErr
	}

	var models []itemViewModel
	if err := query.
		Select(itemPublicViewSelectColumns()).
		Scopes(itemCursorScope(options)).
		Order(itemListOrderClause(options.SortOrder)).
		Limit(options.Limit).
		Offset(options.Offset).
		Scan(&models).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.ItemListResult{}, opErr
	}

	items := make([]domain.Item, 0, len(models))
	for _, model := range models {
		items = append(items, itemViewModelToDomain(model))
	}
	return domain.ItemListResult{
		Items:  items,
		Total:  total,
		Limit:  options.Limit,
		Offset: options.Offset,
	}, nil
}

func (r *ItemRepository) GetByIDForUser(ctx context.Context, userID int64, itemID int64) (domain.Item, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.get_by_id_for_user", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	var model itemViewModel
	if err := itemViewBaseQuery(r.db.WithContext(ctx), userID).
		Select(itemViewSelectColumns()).
		Where("items.id = ?", itemID).
		Limit(1).
		Scan(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.Item{}, opErr
	}
	if model.ID == 0 {
		opErr = domain.ErrNotFound
		return domain.Item{}, opErr
	}
	return itemViewModelToDomain(model), nil
}

func (r *ItemRepository) GetByIDPublic(ctx context.Context, itemID int64) (domain.Item, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.get_by_id_public", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	var model itemViewModel
	if err := itemPublicBaseQuery(r.db.WithContext(ctx)).
		Select(itemPublicViewSelectColumns()).
		Where("items.id = ?", itemID).
		Limit(1).
		Scan(&model).Error; err != nil {
		opErr = mapRepositoryError(err)
		return domain.Item{}, opErr
	}
	if model.ID == 0 {
		opErr = domain.ErrNotFound
		return domain.Item{}, opErr
	}
	return itemViewModelToDomain(model), nil
}

func itemViewBaseQuery(db *gorm.DB, userID int64) *gorm.DB {
	return db.Table("items").
		Joins("JOIN sources ON sources.id = items.source_id").
		Joins(itemCatalogJoin("LEFT JOIN")).
		Joins("LEFT JOIN user_item_states ON user_item_states.item_id = items.id AND user_item_states.user_id = ?", userID).
		Where("sources.user_id = ?", userID).
		Where("items.normalized_url NOT LIKE ?", hiddenAgentOperationLogURLPattern)
}

func itemPublicBaseQuery(db *gorm.DB) *gorm.DB {
	return db.Table("items").
		Joins("JOIN sources ON sources.id = items.source_id").
		Joins("JOIN users ON users.id = sources.user_id AND users.role = 'owner'").
		Joins(itemCatalogJoin("JOIN")).
		Where("items.normalized_url NOT LIKE ? AND sources.type <> ?", hiddenAgentOperationLogURLPattern, "internal")
}

func itemCatalogJoin(join string) string {
	return join + ` LATERAL (
		SELECT id, name FROM source_catalog_entries
		WHERE normalized_url = sources.normalized_url AND official AND license_status = 'allowed'
		ORDER BY id LIMIT 1
	) AS public_catalog ON true`
}

func itemViewSelectColumns() string {
	return `
		items.id,
		items.source_id,
		COALESCE(public_catalog.id, 0) AS catalog_id,
		sources.name AS source_name,
		items.title,
		items.url,
		items.normalized_url,
		items.raw_guid,
		items.content_hash,
		items.summary,
		items.content_snippet,
		items.author,
		items.published_at,
		items.source_updated_at,
		items.fetched_at,
		COALESCE(user_item_states.is_read, false) AS is_read,
		user_item_states.read_at,
		COALESCE(user_item_states.is_favorite, false) AS is_favorite,
		user_item_states.favorited_at,
		COALESCE(user_item_states.is_hidden, false) AS is_hidden,
		user_item_states.hidden_at,
		items.keenable_enriched_at,
		items.created_at,
		items.updated_at`
}

func itemPublicViewSelectColumns() string {
	return `
		items.id,
		items.source_id,
		public_catalog.id AS catalog_id,
		public_catalog.name AS source_name,
		items.title,
		items.url,
		items.normalized_url,
		items.raw_guid,
		items.content_hash,
		items.summary,
		items.content_snippet,
		items.author,
		items.published_at,
		items.source_updated_at,
		items.fetched_at,
		false AS is_read,
		NULL::timestamp with time zone AS read_at,
		false AS is_favorite,
		NULL::timestamp with time zone AS favorited_at,
		false AS is_hidden,
		NULL::timestamp with time zone AS hidden_at,
		items.keenable_enriched_at,
		items.created_at,
		items.updated_at`
}

func itemListOrderClause(order domain.ItemSortOrder) string {
	if order == domain.ItemSortOrderAsc {
		return itemOrderTimeSQL + " ASC, items.id ASC"
	}
	return itemOrderTimeSQL + " DESC, items.id DESC"
}

func itemCursorScope(options domain.ItemListOptions) func(*gorm.DB) *gorm.DB {
	return func(query *gorm.DB) *gorm.DB {
		cursor := options.Cursor
		if cursor == nil {
			return query
		}
		query = query.Where("items.created_at <= ?", cursor.Snapshot)
		if cursor.ID == 0 {
			return query
		}
		operator := "<"
		if options.SortOrder == domain.ItemSortOrderAsc {
			operator = ">"
		}
		return query.Where("("+itemOrderTimeSQL+", items.id) "+operator+" (?, ?)", cursor.Time, cursor.ID)
	}
}

func applyItemStateFilters(query *gorm.DB, options domain.ItemListOptions) *gorm.DB {
	if options.IsRead != nil {
		query = query.Where("COALESCE(user_item_states.is_read, false) = ?", *options.IsRead)
	}
	if options.IsFavorite != nil {
		query = query.Where("COALESCE(user_item_states.is_favorite, false) = ?", *options.IsFavorite)
	}
	if options.IsHidden != nil {
		query = query.Where("COALESCE(user_item_states.is_hidden, false) = ?", *options.IsHidden)
	} else if !options.IncludeHidden {
		query = query.Where("COALESCE(user_item_states.is_hidden, false) = false")
	}
	return query
}

func applyItemSourceFilters(query *gorm.DB, options domain.ItemListOptions) *gorm.DB {
	if options.SourceID > 0 {
		return query.Where("items.source_id = ?", options.SourceID)
	}
	query = query.Where("items.normalized_url NOT LIKE ?", hiddenAgentOperationLogURLPattern)
	if !itemSourceFilterRequiresActive(options) {
		return query
	}
	return query.Where(activeSourceStatusFilter, string(domain.SourceStatusActive))
}

func itemSourceFilterRequiresActive(options domain.ItemListOptions) bool {
	return options.SourceID <= 0
}

type itemLookupCache struct {
	byGUID map[int64]map[string]itemModel
	byURL  map[int64]map[string]itemModel
}

func newItemLookupCache() *itemLookupCache {
	return &itemLookupCache{
		byGUID: make(map[int64]map[string]itemModel),
		byURL:  make(map[int64]map[string]itemModel),
	}
}

func (c *itemLookupCache) store(model itemModel) {
	if model.RawGUID != "" {
		m := c.byGUID[model.SourceID]
		if m == nil {
			m = make(map[string]itemModel)
			c.byGUID[model.SourceID] = m
		}
		m[model.RawGUID] = model
	}
	if model.NormalizedURL != "" {
		m := c.byURL[model.SourceID]
		if m == nil {
			m = make(map[string]itemModel)
			c.byURL[model.SourceID] = m
		}
		m[model.NormalizedURL] = model
	}
}

func (c *itemLookupCache) find(sourceID int64, rawGUID, normalizedURL string) (itemModel, bool) {
	if rawGUID != "" {
		if m, ok := c.byGUID[sourceID]; ok {
			if existing, hit := m[rawGUID]; hit {
				return existing, true
			}
		}
	}
	if normalizedURL != "" {
		if m, ok := c.byURL[sourceID]; ok {
			if existing, hit := m[normalizedURL]; hit {
				return existing, true
			}
		}
	}
	return itemModel{}, false
}

func preloadExistingItems(ctx context.Context, db *gorm.DB, items []domain.Item) (*itemLookupCache, error) {
	cache := newItemLookupCache()
	guidsBySource := make(map[int64]map[string]struct{})
	urlsBySource := make(map[int64]map[string]struct{})
	for _, raw := range items {
		model := itemModelFromDomain(raw)
		if model.SourceID < 1 {
			continue
		}
		if model.RawGUID != "" {
			set := guidsBySource[model.SourceID]
			if set == nil {
				set = make(map[string]struct{})
				guidsBySource[model.SourceID] = set
			}
			set[model.RawGUID] = struct{}{}
		}
		if model.NormalizedURL != "" {
			set := urlsBySource[model.SourceID]
			if set == nil {
				set = make(map[string]struct{})
				urlsBySource[model.SourceID] = set
			}
			set[model.NormalizedURL] = struct{}{}
		}
	}
	const batchSize = 500
	for sourceID, guidSet := range guidsBySource {
		keys := mapKeys(guidSet)
		for _, chunk := range chunkStrings(keys, batchSize) {
			var rows []itemModel
			if err := db.WithContext(ctx).
				Where("source_id = ? AND raw_guid IN ?", sourceID, chunk).
				Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, row := range rows {
				cache.store(row)
			}
		}
	}
	for sourceID, urlSet := range urlsBySource {
		keys := mapKeys(urlSet)
		for _, chunk := range chunkStrings(keys, batchSize) {
			var rows []itemModel
			if err := db.WithContext(ctx).
				Where("source_id = ? AND normalized_url IN ?", sourceID, chunk).
				Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, row := range rows {
				cache.store(row)
			}
		}
	}
	return cache, nil
}

func mapKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	return keys
}

func chunkStrings(values []string, size int) [][]string {
	if len(values) == 0 || size < 1 {
		return nil
	}
	chunks := make([][]string, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		chunks = append(chunks, values[start:end])
	}
	return chunks
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.UTC().Truncate(time.Microsecond).Equal(b.UTC().Truncate(time.Microsecond))
}

func itemRecordUnchanged(existing, next itemModel) bool {
	return existing.Title == next.Title &&
		existing.URL == next.URL &&
		existing.NormalizedURL == next.NormalizedURL &&
		existing.RawGUID == next.RawGUID &&
		existing.ContentHash == next.ContentHash &&
		existing.Summary == next.Summary &&
		existing.ContentSnippet == next.ContentSnippet &&
		existing.Author == next.Author &&
		existing.PublicationVerified == next.PublicationVerified &&
		timePtrEqual(existing.PublishedAt, next.PublishedAt) &&
		timePtrEqual(existing.SourceUpdatedAt, next.SourceUpdatedAt)
}

func upsertItemWithCache(ctx context.Context, db *gorm.DB, item domain.Item, cache *itemLookupCache) (domain.Item, bool, bool, error) {
	item = sanitizeItemText(item)
	model := itemModelFromDomain(item)

	var (
		existing itemModel
		found    bool
		err      error
	)
	if cache != nil {
		existing, found = cache.find(model.SourceID, model.RawGUID, model.NormalizedURL)
	}
	if !found {
		result := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model)
		if result.Error != nil {
			return domain.Item{}, false, false, result.Error
		}
		if result.RowsAffected == 1 {
			if cache != nil {
				cache.store(model)
			}
			return itemModelToDomain(model), true, true, nil
		}
		existing, found, err = findExistingItem(ctx, db, item)
		if err != nil {
			return domain.Item{}, false, false, err
		}
	}
	if found {
		model.ID = existing.ID
		model.CreatedAt = existing.CreatedAt
		model.KeenableEnrichedAt = existing.KeenableEnrichedAt
		if (existing.PublicationVerified && !model.PublicationVerified || model.PublishedAt == nil) &&
			(existing.PublishedAt == nil || model.FetchedAt.IsZero() || !existing.PublishedAt.After(model.FetchedAt)) {
			model.PublishedAt = existing.PublishedAt
			model.PublicationVerified = existing.PublicationVerified
		}
		if itemRecordUnchanged(existing, model) {
			if cache != nil {
				cache.store(existing)
			}
			return itemModelToDomain(existing), false, false, nil
		}
		if err := db.WithContext(ctx).
			Model(&itemModel{}).
			Where("id = ?", existing.ID).
			Select("Title", "URL", "NormalizedURL", "RawGUID", "ContentHash", "Summary", "ContentSnippet", "Author", "PublishedAt", "SourceUpdatedAt", "PublicationVerified", "FetchedAt").
			Updates(&model).Error; err != nil {
			return domain.Item{}, false, false, err
		}
		if cache != nil {
			cache.store(model)
		}
		return itemModelToDomain(model), false, true, nil
	}

	return domain.Item{}, false, false, domain.ErrConflict
}

func findExistingItem(ctx context.Context, db *gorm.DB, item domain.Item) (itemModel, bool, error) {
	var model itemModel
	if item.RawGUID != "" {
		err := db.WithContext(ctx).
			Where("source_id = ? AND raw_guid = ?", item.SourceID, item.RawGUID).
			First(&model).Error
		if err == nil {
			return model, true, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return itemModel{}, false, err
		}
	}

	err := db.WithContext(ctx).
		Where("source_id = ? AND normalized_url = ?", item.SourceID, item.NormalizedURL).
		First(&model).Error
	if err == nil {
		return model, true, nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return itemModel{}, false, nil
	}
	return itemModel{}, false, err
}

func itemModelFromDomain(item domain.Item) itemModel {
	item = sanitizeItemText(item)
	return itemModel{
		ID:                  item.ID,
		SourceID:            item.SourceID,
		Title:               item.Title,
		URL:                 item.URL,
		NormalizedURL:       item.NormalizedURL,
		RawGUID:             item.RawGUID,
		ContentHash:         item.ContentHash,
		Summary:             item.Summary,
		ContentSnippet:      item.ContentSnippet,
		Author:              item.Author,
		PublishedAt:         item.PublishedAt,
		SourceUpdatedAt:     item.SourceUpdatedAt,
		PublicationVerified: item.PublicationVerified,
		KeenableEnrichedAt:  item.KeenableEnrichedAt,
		FetchedAt:           item.FetchedAt,
		CreatedAt:           item.CreatedAt,
		UpdatedAt:           item.UpdatedAt,
	}
}

func sanitizeItemText(item domain.Item) domain.Item {
	item.Title = strings.ToValidUTF8(item.Title, "")
	item.URL = strings.ToValidUTF8(item.URL, "")
	item.NormalizedURL = strings.ToValidUTF8(item.NormalizedURL, "")
	item.RawGUID = strings.ToValidUTF8(item.RawGUID, "")
	item.ContentHash = strings.ToValidUTF8(item.ContentHash, "")
	item.Summary = strings.ToValidUTF8(item.Summary, "")
	item.ContentSnippet = strings.ToValidUTF8(item.ContentSnippet, "")
	item.Author = strings.ToValidUTF8(item.Author, "")
	return item
}

func itemModelToDomain(model itemModel) domain.Item {
	return domain.Item{
		ID:                  model.ID,
		SourceID:            model.SourceID,
		Title:               model.Title,
		URL:                 model.URL,
		NormalizedURL:       model.NormalizedURL,
		RawGUID:             model.RawGUID,
		ContentHash:         model.ContentHash,
		Summary:             model.Summary,
		ContentSnippet:      model.ContentSnippet,
		Author:              model.Author,
		PublishedAt:         model.PublishedAt,
		SourceUpdatedAt:     model.SourceUpdatedAt,
		PublicationVerified: model.PublicationVerified,
		KeenableEnrichedAt:  model.KeenableEnrichedAt,
		FetchedAt:           model.FetchedAt,
		CreatedAt:           model.CreatedAt,
		UpdatedAt:           model.UpdatedAt,
	}
}

func itemViewModelToDomain(model itemViewModel) domain.Item {
	return domain.Item{
		ID:                 model.ID,
		SourceID:           model.SourceID,
		SourceName:         model.SourceName,
		CatalogID:          model.CatalogID,
		SubscriptionID:     model.SourceID,
		SourceKind:         "subscriptions",
		Title:              model.Title,
		URL:                model.URL,
		NormalizedURL:      model.NormalizedURL,
		RawGUID:            model.RawGUID,
		ContentHash:        model.ContentHash,
		Summary:            model.Summary,
		ContentSnippet:     model.ContentSnippet,
		Author:             model.Author,
		PublishedAt:        model.PublishedAt,
		SourceUpdatedAt:    model.SourceUpdatedAt,
		FetchedAt:          model.FetchedAt,
		IsRead:             model.IsRead,
		ReadAt:             model.ReadAt,
		IsFavorite:         model.IsFavorite,
		FavoritedAt:        model.FavoritedAt,
		IsHidden:           model.IsHidden,
		HiddenAt:           model.HiddenAt,
		KeenableEnrichedAt: model.KeenableEnrichedAt,
		CreatedAt:          model.CreatedAt,
		UpdatedAt:          model.UpdatedAt,
	}
}

// ListItemsNeedingPublicationVerification returns recent items whose publication date is missing or unverified.
func (r *ItemRepository) ListItemsNeedingPublicationVerification(ctx context.Context, limit int) ([]domain.Item, error) {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.list_pending_pub_verify", "select", "items")
	var opErr error
	defer func() { finish(opErr) }()

	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	var models []itemModel
	err := r.db.WithContext(ctx).
		Where("publication_verified = false").
		Where("published_at IS NULL OR url LIKE ? OR url LIKE ? OR url LIKE ?", "https://www.bbc.%", "https://sspai.com/post/%", "https://www.qbitai.com/%.html").
		Where("published_at IS NULL OR fetched_at >= ?", cutoff).
		Order("(published_at IS NULL) DESC, fetched_at DESC, id DESC").
		Limit(limit).
		Find(&models).Error
	if err != nil {
		opErr = mapRepositoryError(err)
		return nil, opErr
	}
	items := make([]domain.Item, 0, len(models))
	for _, model := range models {
		items = append(items, itemModelToDomain(model))
	}
	return items, nil
}

// UpdateItemPublicationDate updates an item's published timestamp and verification state.
func (r *ItemRepository) UpdateItemPublicationDate(ctx context.Context, itemID int64, publishedAt *time.Time, verified bool) error {
	ctx, finish := traceRepositoryOperation(ctx, "repository.item.update_publication_date", "update", "items")
	var opErr error
	defer func() { finish(opErr) }()

	updates := map[string]any{
		"publication_verified": verified,
	}
	if publishedAt != nil {
		utc := publishedAt.UTC()
		updates["published_at"] = utc
	}
	result := r.db.WithContext(ctx).
		Model(&itemModel{}).
		Where("id = ?", itemID).
		Updates(updates)
	if result.Error != nil {
		opErr = mapRepositoryError(result.Error)
		return opErr
	}
	if result.RowsAffected == 0 {
		opErr = domain.ErrNotFound
		return opErr
	}
	return nil
}

func upsertManyBatched(
	ctx context.Context,
	tx *gorm.DB,
	items []domain.Item,
	cache *itemLookupCache,
	result *domain.ItemUpsertResult,
) error {
	type pendingInsert struct {
		item  domain.Item
		model itemModel
	}
	var (
		toInsert     []pendingInsert
		toUpdate     []itemModel
		seenInsertID = make(map[string]struct{}, len(items))
		updateByID   = make(map[int64]int)
	)

	for _, raw := range items {
		item := sanitizeItemText(raw)
		model := itemModelFromDomain(item)
		existing, found := cache.find(model.SourceID, model.RawGUID, model.NormalizedURL)
		if !found {
			// 批内去重（同一次 RSS 抓取可能含重复 GUID 或 URL）。
			dup := false
			if model.RawGUID != "" {
				k := fmt.Sprintf("g:%d:%s", model.SourceID, model.RawGUID)
				if _, ok := seenInsertID[k]; ok {
					dup = true
				} else {
					seenInsertID[k] = struct{}{}
				}
			}
			if !dup && model.NormalizedURL != "" {
				k := fmt.Sprintf("u:%d:%s", model.SourceID, model.NormalizedURL)
				if _, ok := seenInsertID[k]; ok {
					dup = true
				} else {
					seenInsertID[k] = struct{}{}
				}
			}
			if dup {
				continue
			}
			toInsert = append(toInsert, pendingInsert{item: item, model: model})
			continue
		}

		model.ID = existing.ID
		model.CreatedAt = existing.CreatedAt
		model.KeenableEnrichedAt = existing.KeenableEnrichedAt
		if (existing.PublicationVerified && !model.PublicationVerified || model.PublishedAt == nil) &&
			(existing.PublishedAt == nil || model.FetchedAt.IsZero() || !existing.PublishedAt.After(model.FetchedAt)) {
			model.PublishedAt = existing.PublishedAt
			model.PublicationVerified = existing.PublicationVerified
		}
		if itemRecordUnchanged(existing, model) {
			cache.store(existing)
			continue
		}
		cache.store(model)
		if pos, exists := updateByID[model.ID]; exists {
			toUpdate[pos] = model
		} else {
			updateByID[model.ID] = len(toUpdate)
			toUpdate = append(toUpdate, model)
		}
	}

	const insertBatchSize = 100
	for start := 0; start < len(toInsert); start += insertBatchSize {
		end := min(start+insertBatchSize, len(toInsert))
		chunk := toInsert[start:end]
		models := make([]itemModel, len(chunk))
		for i := range chunk {
			models[i] = chunk[i].model
		}
		if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&models).Error; err != nil {
			return err
		}
		for i := range models {
			if models[i].ID > 0 {
				cache.store(models[i])
				appendItemUpsertResult(result, itemModelToDomain(models[i]), true)
				continue
			}
			// 并发冲突兜底回查更新。
			upserted, created, changed, err := upsertItemWithCache(ctx, tx, chunk[i].item, cache)
			if err != nil {
				return err
			}
			if created || changed {
				appendItemUpsertResult(result, upserted, created)
			}
		}
	}

	if len(toUpdate) > 0 {
		if err := batchUpdateItems(ctx, tx, toUpdate); err != nil {
			return err
		}
		for _, m := range toUpdate {
			appendItemUpsertResult(result, itemModelToDomain(m), false)
		}
	}
	return nil
}

func batchUpdateItems(ctx context.Context, tx *gorm.DB, models []itemModel) error {
	if len(models) == 0 {
		return nil
	}
	if len(models) == 1 {
		m := models[0]
		return tx.WithContext(ctx).
			Model(&itemModel{}).
			Where("id = ?", m.ID).
			Select("Title", "URL", "NormalizedURL", "RawGUID", "ContentHash", "Summary", "ContentSnippet", "Author", "PublishedAt", "SourceUpdatedAt", "PublicationVerified", "FetchedAt").
			Updates(&m).Error
	}
	const chunkSize = 50
	now := time.Now().UTC()
	for start := 0; start < len(models); start += chunkSize {
		end := min(start+chunkSize, len(models))
		chunk := models[start:end]
		var b strings.Builder
		b.WriteString("UPDATE items AS t SET ")
		b.WriteString("title = v.title, url = v.url, normalized_url = v.normalized_url, raw_guid = v.raw_guid, ")
		b.WriteString("content_hash = v.content_hash, summary = v.summary, content_snippet = v.content_snippet, ")
		b.WriteString("author = v.author, published_at = v.published_at, source_updated_at = v.source_updated_at, ")
		b.WriteString("publication_verified = v.publication_verified, fetched_at = v.fetched_at, updated_at = v.updated_at ")
		b.WriteString("FROM (VALUES ")
		args := make([]any, 0, len(chunk)*14)
		for i, m := range chunk {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString("(CAST(? AS bigint), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS text), CAST(? AS timestamptz), CAST(? AS timestamptz), CAST(? AS boolean), CAST(? AS timestamptz), CAST(? AS timestamptz))")
			args = append(args,
				m.ID, m.Title, m.URL, m.NormalizedURL, m.RawGUID,
				m.ContentHash, m.Summary, m.ContentSnippet, m.Author,
				m.PublishedAt, m.SourceUpdatedAt, m.PublicationVerified, m.FetchedAt, now,
			)
		}
		b.WriteString(") AS v(id, title, url, normalized_url, raw_guid, content_hash, summary, content_snippet, author, published_at, source_updated_at, publication_verified, fetched_at, updated_at) ")
		b.WriteString("WHERE t.id = v.id")
		if err := tx.WithContext(ctx).Exec(b.String(), args...).Error; err != nil {
			return err
		}
	}
	return nil
}
