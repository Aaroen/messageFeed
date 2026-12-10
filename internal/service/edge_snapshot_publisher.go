package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"messagefeed/internal/domain"
	"net/http"
	"strings"
	"time"
)

const (
	defaultEdgeSnapshotLimit = 30
	edgeSnapshotMaxHTMLRunes = 32768
	edgeSnapshotMaxTextRunes = 16384
)

type edgeSnapshotRecommendationReader interface {
	ListRecommendations(ctx context.Context, input ListRecommendationsInput) (ListItemsResult, error)
}

type edgeSnapshotTimelineReader interface {
	ListItems(ctx context.Context, input ListItemsInput) (ListItemsResult, error)
}

type EdgeSnapshotPublisher struct {
	recommendations edgeSnapshotRecommendationReader
	timeline        edgeSnapshotTimelineReader
	baseURL         string
	token           string
	limit           int
	httpClient      *http.Client
	now             func() time.Time
}

type edgeSnapshotPayload struct {
	Kind      string             `json:"kind"`
	UpdatedAt string             `json:"updated_at"`
	Total     int64              `json:"total"`
	Items     []edgeSnapshotItem `json:"items"`
}

type edgeSnapshotItem struct {
	ID              int64      `json:"id"`
	SourceID        int64      `json:"source_id"`
	CatalogID       int64      `json:"catalog_id,omitempty"`
	SubscriptionID  int64      `json:"subscription_id,omitempty"`
	SourceKind      string     `json:"source_kind,omitempty"`
	SourceName      string     `json:"source_name,omitempty"`
	Title           string     `json:"title"`
	URL             string     `json:"url"`
	Summary         string     `json:"summary,omitempty"`
	ContentSnippet  string     `json:"content_snippet,omitempty"`
	ContentText     string     `json:"content_text,omitempty"`
	ContentHTML     string     `json:"content_html,omitempty"`
	Author          string     `json:"author,omitempty"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	SourceUpdatedAt *time.Time `json:"source_updated_at,omitempty"`
	FetchedAt       time.Time  `json:"fetched_at"`
	IsRead          bool       `json:"is_read"`
	IsFavorite      bool       `json:"is_favorite"`
	IsHidden        bool       `json:"is_hidden"`
}

func NewEdgeSnapshotPublisher(
	recommendations edgeSnapshotRecommendationReader,
	timeline edgeSnapshotTimelineReader,
	baseURL string,
	token string,
	limit int,
	httpClient *http.Client,
) *EdgeSnapshotPublisher {
	if limit <= 0 {
		limit = defaultEdgeSnapshotLimit
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &EdgeSnapshotPublisher{
		recommendations: recommendations,
		timeline:        timeline,
		baseURL:         strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:           strings.TrimSpace(token),
		limit:           limit,
		httpClient:      httpClient,
		now:             time.Now,
	}
}

func (p *EdgeSnapshotPublisher) Enabled() bool {
	return p != nil && p.baseURL != "" && p.token != "" && p.httpClient != nil
}

type EdgeSnapshotSummary struct {
	RecommendationsCount int
	SubscriptionsCount   int
}

func (p *EdgeSnapshotPublisher) PublishOnce(ctx context.Context) error {
	_, err := p.PublishDetailed(ctx)
	return err
}

func (p *EdgeSnapshotPublisher) PublishDetailed(ctx context.Context) (EdgeSnapshotSummary, error) {
	var summary EdgeSnapshotSummary
	if !p.Enabled() {
		return summary, nil
	}
	if p.recommendations != nil {
		recResult, err := p.recommendations.ListRecommendations(ctx, ListRecommendationsInput{
			Limit: p.limit,
			Order: "desc",
		})
		if err != nil {
			return summary, fmt.Errorf("list recommendations for edge snapshot: %w", err)
		}
		if err := p.putSnapshot(ctx, "recommendations", recResult.Total, recResult.Items); err != nil {
			return summary, err
		}
		summary.RecommendationsCount = len(recResult.Items)
	}
	if p.timeline != nil {
		subResult, err := p.timeline.ListItems(ctx, ListItemsInput{
			Limit: p.limit,
			Order: "desc",
		})
		if err != nil {
			return summary, fmt.Errorf("list timeline for edge snapshot: %w", err)
		}
		if err := p.putSnapshot(ctx, "subscriptions", subResult.Total, subResult.Items); err != nil {
			return summary, err
		}
		summary.SubscriptionsCount = len(subResult.Items)
	}
	return summary, nil
}

func (p *EdgeSnapshotPublisher) putSnapshot(ctx context.Context, kind string, total int64, items []domain.Item) error {
	mapped := make([]edgeSnapshotItem, 0, len(items))
	for _, item := range items {
		mapped = append(mapped, mapEdgeSnapshotItem(item))
	}
	if total < int64(len(mapped)) {
		total = int64(len(mapped))
	}
	payload := edgeSnapshotPayload{
		Kind:      kind,
		UpdatedAt: p.now().UTC().Format(time.RFC3339),
		Total:     total,
		Items:     mapped,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal %s snapshot: %w", kind, err)
	}
	endpoint := p.baseURL + "/" + kind
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create %s snapshot request: %w", kind, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("upload %s snapshot: %w", kind, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("upload %s snapshot failed with HTTP %d: %s", kind, resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

func mapEdgeSnapshotItem(item domain.Item) edgeSnapshotItem {
	return edgeSnapshotItem{
		ID:              item.ID,
		SourceID:        item.SourceID,
		CatalogID:       item.CatalogID,
		SubscriptionID:  item.SubscriptionID,
		SourceKind:      item.SourceKind,
		SourceName:      item.SourceName,
		Title:           item.Title,
		URL:             item.URL,
		Summary:         truncateSnapshotRunes(item.Summary, edgeSnapshotMaxTextRunes),
		ContentSnippet:  truncateSnapshotRunes(item.ContentSnippet, edgeSnapshotMaxHTMLRunes),
		Author:          item.Author,
		PublishedAt:     item.PublishedAt,
		SourceUpdatedAt: item.SourceUpdatedAt,
		FetchedAt:       item.FetchedAt,
		IsRead:          false,
		IsFavorite:      false,
		IsHidden:        false,
	}
}

func truncateSnapshotRunes(raw string, limit int) string {
	if limit <= 0 || raw == "" {
		return raw
	}
	runes := []rune(raw)
	if len(runes) <= limit {
		return raw
	}
	return string(runes[:limit])
}
