package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"messagefeed/internal/domain"
	"messagefeed/internal/fetcher"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
)

const (
	DefaultSourceFetchIntervalSeconds = 3600
	fetchActiveSourcesConcurrency     = 4
	defaultSourceCatalogCheckLimit    = 20
	maxSourceCatalogCheckLimit        = 50
	sourceCatalogCheckBodyBytes       = 4096
)

type SourceRepository interface {
	Create(ctx context.Context, source domain.Source) (domain.Source, error)
	ListByUser(ctx context.Context, userID int64) ([]domain.Source, error)
	GetByID(ctx context.Context, userID int64, id int64) (domain.Source, error)
	Update(ctx context.Context, source domain.Source) (domain.Source, error)
	UpdateFetchResult(ctx context.Context, source domain.Source) (domain.Source, error)
}

type SourceCatalogRepository interface {
	List(ctx context.Context, options domain.SourceCatalogListOptions) (domain.SourceCatalogListResult, error)
	GetByIDs(ctx context.Context, ids []int64) ([]domain.SourceCatalogEntry, error)
	UpdateHealthCheck(ctx context.Context, entry domain.SourceCatalogEntry) (domain.SourceCatalogEntry, error)
}

type ItemRepository interface {
	UpsertMany(ctx context.Context, items []domain.Item) (domain.ItemUpsertResult, error)
}

type SourceImportJobRepository interface {
	Create(ctx context.Context, job domain.SourceImportJob) (domain.SourceImportJob, error)
	ListByUser(ctx context.Context, options domain.SourceImportJobListOptions) (domain.SourceImportJobListResult, error)
}

type SourceFetchJobQueueRepository interface {
	CreateJob(ctx context.Context, job domain.SourceFetchJob) (domain.SourceFetchJob, error)
	ListJobsByIDs(ctx context.Context, options domain.SourceFetchJobListByIDsOptions) ([]domain.SourceFetchJob, error)
	ListAttemptsByJob(ctx context.Context, options domain.SourceFetchAttemptListOptions) (domain.SourceFetchAttemptListResult, error)
}

type FeedFetcher interface {
	Fetch(ctx context.Context, source domain.Source) (domain.FeedFetchResult, error)
}

type SourceService struct {
	repository             SourceRepository
	catalogRepository      SourceCatalogRepository
	importJobRepo          SourceImportJobRepository
	fetchJobRepo           SourceFetchJobQueueRepository
	itemRepository         ItemRepository
	feedFetcher            FeedFetcher
	catalogCheckHTTPClient *http.Client
	now                    func() time.Time
}

type SourceServiceOption func(*SourceService)

func WithItemRepository(repository ItemRepository) SourceServiceOption {
	return func(service *SourceService) {
		service.itemRepository = repository
	}
}

func WithSourceCatalogRepository(repository SourceCatalogRepository) SourceServiceOption {
	return func(service *SourceService) {
		service.catalogRepository = repository
	}
}

func WithSourceImportJobRepository(repository SourceImportJobRepository) SourceServiceOption {
	return func(service *SourceService) {
		service.importJobRepo = repository
	}
}

func WithSourceFetchJobRepository(repository SourceFetchJobQueueRepository) SourceServiceOption {
	return func(service *SourceService) {
		service.fetchJobRepo = repository
	}
}

func WithFeedFetcher(feedFetcher FeedFetcher) SourceServiceOption {
	return func(service *SourceService) {
		service.feedFetcher = feedFetcher
	}
}

func WithSourceCatalogCheckHTTPClient(httpClient *http.Client) SourceServiceOption {
	return func(service *SourceService) {
		if httpClient != nil {
			service.catalogCheckHTTPClient = httpClient
		}
	}
}

func WithNow(now func() time.Time) SourceServiceOption {
	return func(service *SourceService) {
		if now != nil {
			service.now = now
		}
	}
}

func NewSourceService(repository SourceRepository, options ...SourceServiceOption) *SourceService {
	service := &SourceService{
		repository: repository,
		catalogCheckHTTPClient: &http.Client{
			Timeout:   5 * time.Second,
			Transport: fetcher.NewSafeTransport(),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return fmt.Errorf("redirect must use http or https")
				}
				return nil
			},
		},
		now: time.Now,
	}
	for _, option := range options {
		option(service)
	}
	return service
}

type CreateSourceInput struct {
	UserID               int64
	Name                 string
	Type                 domain.SourceType
	URL                  string
	FetchIntervalSeconds int
	NextFetchAt          *time.Time
	Tags                 []string
	Weight               int
}

type UpdateSourceInput struct {
	UserID               int64
	ID                   int64
	Name                 *string
	Type                 *domain.SourceType
	URL                  *string
	Status               *domain.SourceStatus
	FetchIntervalSeconds *int
	Tags                 *[]string
	Weight               *int
}

type FetchSourceInput struct {
	UserID int64
	ID     int64
}

type SourceURLTestInput struct {
	UserID int64
	URL    string
}

type SourceURLTestResult struct {
	URL           string
	Status        int
	ContentType   string
	FeedDetected  bool
	HealthStatus  domain.SourceCatalogHealthStatus
	HealthMessage string
	NormalizedURL string
}

type FetchActiveSourcesInput struct {
	UserID int64
}

type SourceFetchStatusInput struct {
	UserID int64
	JobIDs []int64
}

type ListSourceCatalogInput struct {
	UserID         int64
	CatalogID      int64
	SubscriptionID int64
	Category       string
	Query          string
	Language       string
	Country        string
	HealthStatus   domain.SourceCatalogHealthStatus
	LicenseStatus  domain.SourceCatalogLicenseStatus
	Subscribed     *bool
	Limit          int
	Offset         int
}

type ListSourceCatalogResult struct {
	Entries []domain.SourceCatalogEntry
	Total   int64
	Limit   int
	Offset  int
}

type CheckSourceCatalogInput struct {
	UserID     int64
	CatalogIDs []int64
	Limit      int
}

type CheckSourceCatalogResult struct {
	RequestedCount int
	CheckedCount   int
	FailureCount   int
	Checks         []SourceCatalogCheckResult
}

type SourceCatalogCheckResult struct {
	Entry domain.SourceCatalogEntry
	Error string
}

type ImportCatalogSourcesInput struct {
	UserID     int64
	CatalogIDs []int64
}

type ImportURLSourcesInput struct {
	UserID     int64
	URLs       []string
	ImportType domain.SourceImportType
}

type ListSourceImportJobsInput struct {
	UserID int64
	Limit  int
	Offset int
}

type ImportSourceResult struct {
	RequestedCount int
	SuccessCount   int
	FailureCount   int
	Sources        []domain.Source
	Errors         []ImportSourceError
	ImportJob      *domain.SourceImportJob
}

type ImportSourceError struct {
	Reference string `json:"reference"`
	Message   string `json:"message"`
}

type FetchSourceResult struct {
	Source       domain.Source
	ItemCount    int
	CreatedCount int
	UpdatedCount int
}

type FetchSourceError struct {
	SourceID   int64
	SourceName string
	Message    string
}

type FetchSourcesResult struct {
	RequestedCount int
	SuccessCount   int
	FailureCount   int
	Async          bool
	QueuedCount    int
	JobIDs         []int64
	Sources        []domain.Source
	Errors         []FetchSourceError
}

type SourceFetchStatusResult struct {
	RequestedCount     int
	CompletedCount     int
	QueuedCount        int
	RunningCount       int
	SuccessCount       int
	FailureCount       int
	CreatedCount       int
	UpdatedCount       int
	UpdatedSourceCount int
	Done               bool
	Sources            []domain.Source
	Errors             []FetchSourceError
}

type ListSourceImportJobsResult struct {
	Jobs   []domain.SourceImportJob
	Total  int64
	Limit  int
	Offset int
}

type fetchSourceAttempt struct {
	source domain.Source
	result FetchSourceResult
	err    error
}

func (s *SourceService) CreateSource(ctx context.Context, input CreateSourceInput) (domain.Source, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.create",
		attribute.Int64("user.id", input.UserID),
		attribute.String("source.url", input.URL),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.repository == nil {
		opErr = fmt.Errorf("source service is not configured")
		return domain.Source{}, opErr
	}

	sourceType := input.Type
	if sourceType == "" {
		sourceType = domain.SourceTypeRSS
	}
	if !sourceType.Valid() {
		opErr = fmt.Errorf("%w: unsupported source type", domain.ErrInvalidInput)
		return domain.Source{}, opErr
	}

	normalizedURL, host, err := NormalizeSourceURL(input.URL)
	if err != nil {
		opErr = err
		return domain.Source{}, opErr
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = host
	}

	fetchInterval := input.FetchIntervalSeconds
	if fetchInterval == 0 {
		fetchInterval = DefaultSourceFetchIntervalSeconds
	}
	if fetchInterval < 0 {
		opErr = fmt.Errorf("%w: fetch_interval_seconds must be non-negative", domain.ErrInvalidInput)
		return domain.Source{}, opErr
	}

	nextFetchAt := input.NextFetchAt
	if nextFetchAt == nil && fetchInterval > 0 {
		now := s.now().UTC()
		nextFetchAt = &now
	}

	source := domain.Source{
		UserID:               input.UserID,
		Name:                 name,
		Type:                 sourceType,
		URL:                  strings.TrimSpace(input.URL),
		NormalizedURL:        normalizedURL,
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: fetchInterval,
		NextFetchAt:          nextFetchAt,
		Tags:                 normalizeTags(input.Tags),
		Weight:               input.Weight,
	}

	created, err := s.repository.Create(ctx, source)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			opErr = fmt.Errorf("%w: source already exists", domain.ErrConflict)
			return domain.Source{}, opErr
		}
		opErr = err
		return domain.Source{}, opErr
	}
	span.SetAttributes(attribute.Int64("source.id", created.ID))
	return created, nil
}

func (s *SourceService) ListSources(ctx context.Context, userID int64) ([]domain.Source, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.list",
		attribute.Int64("user.id", userID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.repository == nil {
		opErr = fmt.Errorf("source service is not configured")
		return nil, opErr
	}
	sources, err := s.repository.ListByUser(ctx, userID)
	if err != nil {
		opErr = err
		return nil, opErr
	}
	span.SetAttributes(attribute.Int("source.count", len(sources)))
	return sources, nil
}

func (s *SourceService) FetchActiveSources(ctx context.Context, input FetchActiveSourcesInput) (FetchSourcesResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.fetch_active",
		attribute.Int64("user.id", input.UserID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return FetchSourcesResult{}, opErr
	}

	sources, err := s.ListSources(ctx, input.UserID)
	if err != nil {
		opErr = err
		return FetchSourcesResult{}, opErr
	}

	activeSources := make([]domain.Source, 0, len(sources))
	for _, source := range sources {
		sourceURL := strings.ToLower(strings.TrimSpace(source.URL))
		if source.Status == domain.SourceStatusActive && !strings.HasPrefix(sourceURL, "messagefeed://ai/") && !strings.HasPrefix(sourceURL, "keenable://") {
			activeSources = append(activeSources, source)
		}
	}

	if s.fetchJobRepo != nil {
		result, err := s.enqueueActiveSourceFetchJobs(ctx, activeSources)
		if err != nil {
			opErr = err
			return FetchSourcesResult{}, opErr
		}
		span.SetAttributes(
			attribute.Int("source.fetch_requested", result.RequestedCount),
			attribute.Int("source.fetch_queued", result.QueuedCount),
			attribute.Bool("source.fetch_async", true),
		)
		return result, nil
	}

	attempts := s.fetchSources(ctx, input.UserID, activeSources)
	result := FetchSourcesResult{
		RequestedCount: len(activeSources),
		Sources:        make([]domain.Source, 0, len(attempts)),
		Errors:         make([]FetchSourceError, 0),
	}
	for _, attempt := range attempts {
		if attempt.err != nil {
			result.FailureCount++
			result.Errors = append(result.Errors, FetchSourceError{
				SourceID:   attempt.source.ID,
				SourceName: attempt.source.Name,
				Message:    sourceImportErrorMessage(attempt.err),
			})
			continue
		}
		result.SuccessCount++
		result.Sources = append(result.Sources, attempt.result.Source)
	}
	span.SetAttributes(
		attribute.Int("source.fetch_requested", result.RequestedCount),
		attribute.Int("source.fetch_success", result.SuccessCount),
		attribute.Int("source.fetch_failed", result.FailureCount),
	)
	return result, nil
}

func (s *SourceService) GetFetchStatus(ctx context.Context, input SourceFetchStatusInput) (SourceFetchStatusResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.fetch_status",
		attribute.Int64("user.id", input.UserID),
		attribute.Int("source_fetch_job.requested", len(input.JobIDs)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.repository == nil || s.fetchJobRepo == nil {
		opErr = fmt.Errorf("source fetch status service is not configured")
		return SourceFetchStatusResult{}, opErr
	}
	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return SourceFetchStatusResult{}, opErr
	}
	jobIDs := uniquePositiveIDs(input.JobIDs)
	if len(jobIDs) == 0 {
		opErr = fmt.Errorf("%w: job_ids must not be empty", domain.ErrInvalidInput)
		return SourceFetchStatusResult{}, opErr
	}

	jobs, err := s.fetchJobRepo.ListJobsByIDs(ctx, domain.SourceFetchJobListByIDsOptions{
		UserID: input.UserID,
		IDs:    jobIDs,
	})
	if err != nil {
		opErr = err
		return SourceFetchStatusResult{}, opErr
	}
	sources, err := s.repository.ListByUser(ctx, input.UserID)
	if err != nil {
		opErr = err
		return SourceFetchStatusResult{}, opErr
	}
	sourcesByID := make(map[int64]domain.Source, len(sources))
	for _, source := range sources {
		sourcesByID[source.ID] = source
	}

	result := SourceFetchStatusResult{
		RequestedCount: len(jobs),
		Sources:        make([]domain.Source, 0),
		Errors:         make([]FetchSourceError, 0),
	}
	for _, job := range jobs {
		switch job.Status {
		case domain.SourceFetchJobStatusQueued:
			result.QueuedCount++
		case domain.SourceFetchJobStatusRunning:
			result.RunningCount++
		case domain.SourceFetchJobStatusSucceeded:
			result.SuccessCount++
			result.CompletedCount++
		case domain.SourceFetchJobStatusFailed, domain.SourceFetchJobStatusCanceled:
			result.FailureCount++
			result.CompletedCount++
			source := sourcesByID[job.SourceID]
			result.Errors = append(result.Errors, FetchSourceError{
				SourceID:   job.SourceID,
				SourceName: source.Name,
				Message:    job.LastError,
			})
		}

		attempt, ok, err := s.latestFetchAttempt(ctx, input.UserID, job.ID)
		if err != nil {
			opErr = err
			return SourceFetchStatusResult{}, opErr
		}
		if !ok || attempt.Status != domain.SourceFetchAttemptStatusSucceeded {
			continue
		}
		result.CreatedCount += attempt.CreatedCount
		result.UpdatedCount += attempt.UpdatedCount
		if attempt.CreatedCount > 0 {
			result.UpdatedSourceCount++
			if source, ok := sourcesByID[job.SourceID]; ok {
				result.Sources = append(result.Sources, source)
			}
		}
	}
	result.Done = result.RequestedCount > 0 && result.CompletedCount >= result.RequestedCount
	span.SetAttributes(
		attribute.Int("source_fetch_job.completed", result.CompletedCount),
		attribute.Int("source_fetch_job.success", result.SuccessCount),
		attribute.Int("source_fetch_job.failed", result.FailureCount),
		attribute.Int("source_fetch_job.created_items", result.CreatedCount),
	)
	return result, nil
}

func (s *SourceService) enqueueActiveSourceFetchJobs(ctx context.Context, sources []domain.Source) (FetchSourcesResult, error) {
	now := s.now().UTC()
	result := FetchSourcesResult{
		RequestedCount: len(sources),
		Async:          true,
		JobIDs:         make([]int64, 0, len(sources)),
		Sources:        make([]domain.Source, 0, len(sources)),
		Errors:         make([]FetchSourceError, 0),
	}
	for _, source := range sources {
		job, err := s.fetchJobRepo.CreateJob(ctx, domain.SourceFetchJob{
			UserID:      source.UserID,
			SourceID:    source.ID,
			Status:      domain.SourceFetchJobStatusQueued,
			Trigger:     domain.SourceFetchTriggerManual,
			ScheduledAt: now,
			MaxAttempts: 1,
			Priority:    source.FetchPriority,
		})
		if err != nil {
			result.FailureCount++
			result.Errors = append(result.Errors, FetchSourceError{
				SourceID:   source.ID,
				SourceName: source.Name,
				Message:    sourceImportErrorMessage(err),
			})
			continue
		}
		result.QueuedCount++
		result.JobIDs = append(result.JobIDs, job.ID)
		result.Sources = append(result.Sources, source)
	}
	return result, nil
}

func (s *SourceService) latestFetchAttempt(ctx context.Context, userID int64, jobID int64) (domain.SourceFetchAttempt, bool, error) {
	result, err := s.fetchJobRepo.ListAttemptsByJob(ctx, domain.SourceFetchAttemptListOptions{
		UserID: userID,
		JobID:  jobID,
		Limit:  100,
		Offset: 0,
	})
	if err != nil {
		return domain.SourceFetchAttempt{}, false, err
	}
	if len(result.Attempts) == 0 {
		return domain.SourceFetchAttempt{}, false, nil
	}
	latest := result.Attempts[0]
	for _, attempt := range result.Attempts[1:] {
		if attempt.AttemptNumber > latest.AttemptNumber || (attempt.AttemptNumber == latest.AttemptNumber && attempt.ID > latest.ID) {
			latest = attempt
		}
	}
	return latest, true, nil
}

func (s *SourceService) fetchSources(ctx context.Context, userID int64, sources []domain.Source) []fetchSourceAttempt {
	if len(sources) == 0 {
		return nil
	}

	sem := make(chan struct{}, fetchActiveSourcesConcurrency)
	results := make(chan fetchSourceAttempt, len(sources))
	var wg sync.WaitGroup
	for _, source := range sources {
		wg.Add(1)
		observability.SafeGo(nil, "service.source.batch_fetch", func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results <- fetchSourceAttempt{source: source, err: ctx.Err()}
				return
			}

			result, err := s.TriggerFetch(ctx, FetchSourceInput{
				UserID: userID,
				ID:     source.ID,
			})
			results <- fetchSourceAttempt{source: source, result: result, err: err}
		})
	}
	wg.Wait()
	close(results)

	attempts := make([]fetchSourceAttempt, 0, len(sources))
	for result := range results {
		attempts = append(attempts, result)
	}
	return attempts
}

func (s *SourceService) ListSourceCatalog(ctx context.Context, input ListSourceCatalogInput) (ListSourceCatalogResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_catalog.list",
		attribute.Int64("user.id", input.UserID),
		attribute.String("source_catalog.category", input.Category),
		attribute.String("source_catalog.query", input.Query),
		attribute.String("source_catalog.language", input.Language),
		attribute.String("source_catalog.country", input.Country),
		attribute.String("source_catalog.health_status", string(input.HealthStatus)),
		attribute.String("source_catalog.license_status", string(input.LicenseStatus)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.catalogRepository == nil {
		opErr = fmt.Errorf("source catalog service is not configured")
		return ListSourceCatalogResult{}, opErr
	}
	if input.CatalogID < 0 || input.SubscriptionID < 0 {
		return ListSourceCatalogResult{}, domain.ErrInvalidInput
	}
	if input.HealthStatus != "" && !input.HealthStatus.Valid() {
		opErr = fmt.Errorf("%w: unsupported source catalog health_status", domain.ErrInvalidInput)
		return ListSourceCatalogResult{}, opErr
	}
	if input.LicenseStatus != "" && !input.LicenseStatus.Valid() {
		opErr = fmt.Errorf("%w: unsupported source catalog license_status", domain.ErrInvalidInput)
		return ListSourceCatalogResult{}, opErr
	}
	result, err := s.catalogRepository.List(ctx, domain.SourceCatalogListOptions{
		UserID:         input.UserID,
		CatalogID:      input.CatalogID,
		SubscriptionID: input.SubscriptionID,
		Category:       strings.TrimSpace(input.Category),
		Query:          strings.TrimSpace(input.Query),
		Language:       strings.TrimSpace(input.Language),
		Country:        strings.TrimSpace(input.Country),
		HealthStatus:   input.HealthStatus,
		LicenseStatus:  input.LicenseStatus,
		Subscribed:     input.Subscribed,
		Limit:          input.Limit,
		Offset:         input.Offset,
	})
	if err != nil {
		opErr = err
		return ListSourceCatalogResult{}, opErr
	}
	span.SetAttributes(attribute.Int("source_catalog.count", len(result.Entries)))
	return ListSourceCatalogResult{
		Entries: result.Entries,
		Total:   result.Total,
		Limit:   result.Limit,
		Offset:  result.Offset,
	}, nil
}

func (s *SourceService) CheckSourceCatalog(ctx context.Context, input CheckSourceCatalogInput) (CheckSourceCatalogResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_catalog.check",
		attribute.Int64("user.id", input.UserID),
		attribute.Int("source_catalog.requested", len(input.CatalogIDs)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.catalogRepository == nil {
		opErr = fmt.Errorf("source catalog service is not configured")
		return CheckSourceCatalogResult{}, opErr
	}
	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return CheckSourceCatalogResult{}, opErr
	}

	entries, err := s.sourceCatalogCheckEntries(ctx, input)
	if err != nil {
		opErr = err
		return CheckSourceCatalogResult{}, opErr
	}

	result := CheckSourceCatalogResult{RequestedCount: len(entries), Checks: make([]SourceCatalogCheckResult, 0, len(entries))}
	for _, entry := range entries {
		check := s.checkSourceCatalogEntry(ctx, entry)
		updated, err := s.catalogRepository.UpdateHealthCheck(ctx, check)
		if err != nil {
			result.FailureCount++
			result.Checks = append(result.Checks, SourceCatalogCheckResult{Entry: check, Error: err.Error()})
			continue
		}
		result.CheckedCount++
		result.Checks = append(result.Checks, SourceCatalogCheckResult{Entry: updated})
	}
	span.SetAttributes(
		attribute.Int("source_catalog.checked", result.CheckedCount),
		attribute.Int("source_catalog.failed", result.FailureCount),
	)
	return result, nil
}

func (s *SourceService) sourceCatalogCheckEntries(ctx context.Context, input CheckSourceCatalogInput) ([]domain.SourceCatalogEntry, error) {
	ids := uniquePositiveIDs(input.CatalogIDs)
	if len(ids) > 0 {
		if len(ids) > maxSourceCatalogCheckLimit {
			ids = ids[:maxSourceCatalogCheckLimit]
		}
		return s.catalogRepository.GetByIDs(ctx, ids)
	}

	limit := input.Limit
	if limit <= 0 {
		limit = defaultSourceCatalogCheckLimit
	}
	if limit > maxSourceCatalogCheckLimit {
		limit = maxSourceCatalogCheckLimit
	}
	result, err := s.catalogRepository.List(ctx, domain.SourceCatalogListOptions{
		UserID: input.UserID,
		Limit:  limit,
		Offset: 0,
	})
	if err != nil {
		return nil, err
	}
	return result.Entries, nil
}

func (s *SourceService) checkSourceCatalogEntry(ctx context.Context, entry domain.SourceCatalogEntry) domain.SourceCatalogEntry {
	checkedAt := s.now().UTC()
	entry.LastCheckedAt = &checkedAt
	entry.LastCheckError = ""
	entry.LastCheckHTTPStatus = nil
	entry.LastCheckContentType = ""

	parsed, err := url.Parse(entry.FeedURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		entry.HealthStatus = domain.SourceCatalogHealthUnreachable
		entry.LastCheckError = "feed url must use http or https"
		return entry
	}

	statusCode, contentType, bodyPrefix, err := s.probeSourceCatalogURL(ctx, entry.FeedURL)
	if statusCode > 0 {
		entry.LastCheckHTTPStatus = &statusCode
	}
	entry.LastCheckContentType = contentType
	if err != nil {
		entry.HealthStatus = domain.SourceCatalogHealthUnreachable
		entry.LastCheckError = truncateError(err.Error(), 500)
		return entry
	}

	entry.HealthStatus, entry.LastCheckError = sourceCatalogHealthFromProbe(statusCode, contentType, bodyPrefix)
	return entry
}

func (s *SourceService) probeSourceCatalogURL(ctx context.Context, rawURL string) (int, string, []byte, error) {
	statusCode, contentType, bodyPrefix, err := s.probeSourceCatalogURLWithMethod(ctx, http.MethodHead, rawURL)
	if err == nil && statusCode >= http.StatusOK && statusCode < http.StatusMultipleChoices && feedContentType(contentType) {
		return statusCode, contentType, bodyPrefix, nil
	}
	if err == nil && statusCode > 0 && statusCode != http.StatusMethodNotAllowed && statusCode != http.StatusNotImplemented && contentType != "" && feedContentType(contentType) {
		return statusCode, contentType, bodyPrefix, nil
	}
	return s.probeSourceCatalogURLWithMethod(ctx, http.MethodGet, rawURL)
}

func (s *SourceService) probeSourceCatalogURLWithMethod(ctx context.Context, method string, rawURL string) (int, string, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return 0, "", nil, fmt.Errorf("build source catalog check request: %w", err)
	}
	request.Header.Set("User-Agent", "messageFeed/0.1")
	request.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/json, application/xml, text/xml, */*")

	httpClient := s.catalogCheckHTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second, Transport: fetcher.NewSafeTransport()}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return 0, "", nil, fmt.Errorf("source catalog check request: %w", err)
	}
	defer response.Body.Close()

	contentType := response.Header.Get("Content-Type")
	if method == http.MethodHead {
		return response.StatusCode, contentType, nil, nil
	}
	bodyPrefix, err := io.ReadAll(io.LimitReader(response.Body, sourceCatalogCheckBodyBytes))
	if err != nil {
		return response.StatusCode, contentType, nil, fmt.Errorf("read source catalog check response: %w", err)
	}
	return response.StatusCode, contentType, bodyPrefix, nil
}

func sourceCatalogHealthFromProbe(statusCode int, contentType string, bodyPrefix []byte) (domain.SourceCatalogHealthStatus, string) {
	if statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
		if statusCode >= http.StatusInternalServerError {
			return domain.SourceCatalogHealthDegraded, fmt.Sprintf("unexpected http status %d", statusCode)
		}
		return domain.SourceCatalogHealthUnreachable, fmt.Sprintf("unexpected http status %d", statusCode)
	}
	if feedContentType(contentType) || feedBodyPrefix(bodyPrefix) {
		return domain.SourceCatalogHealthHealthy, ""
	}
	return domain.SourceCatalogHealthDegraded, "response content type does not look like a feed"
}

func feedContentType(contentType string) bool {
	value := strings.ToLower(contentType)
	return strings.Contains(value, "rss") ||
		strings.Contains(value, "atom") ||
		strings.Contains(value, "feed") ||
		strings.Contains(value, "xml") ||
		strings.Contains(value, "json")
}

func feedBodyPrefix(bodyPrefix []byte) bool {
	value := strings.ToLower(strings.TrimSpace(string(bodyPrefix)))
	return strings.Contains(value, "<rss") ||
		strings.Contains(value, "<feed") ||
		strings.Contains(value, "<rdf") ||
		strings.Contains(value, "\"items\"") ||
		strings.Contains(value, "\"version\"")
}

func (s *SourceService) ImportCatalogSources(ctx context.Context, input ImportCatalogSourcesInput) (ImportSourceResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.import_catalog",
		attribute.Int64("user.id", input.UserID),
		attribute.Int("source_catalog.requested", len(input.CatalogIDs)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.catalogRepository == nil {
		opErr = fmt.Errorf("source catalog service is not configured")
		return ImportSourceResult{}, opErr
	}
	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return ImportSourceResult{}, opErr
	}
	ids := uniquePositiveIDs(input.CatalogIDs)
	if len(ids) == 0 {
		opErr = fmt.Errorf("%w: catalog_ids must not be empty", domain.ErrInvalidInput)
		return ImportSourceResult{}, opErr
	}

	entries, err := s.catalogRepository.GetByIDs(ctx, ids)
	if err != nil {
		opErr = err
		return ImportSourceResult{}, opErr
	}
	byID := make(map[int64]domain.SourceCatalogEntry, len(entries))
	for _, entry := range entries {
		byID[entry.ID] = entry
	}

	result := ImportSourceResult{RequestedCount: len(ids)}
	for _, id := range ids {
		entry, ok := byID[id]
		if !ok {
			result.Errors = append(result.Errors, ImportSourceError{Reference: strconv.FormatInt(id, 10), Message: "catalog entry not found"})
			result.FailureCount++
			continue
		}
		if entry.LicenseStatus != domain.SourceCatalogLicenseAllowed {
			result.Errors = append(result.Errors, ImportSourceError{Reference: entry.Name, Message: "catalog entry license is not allowed"})
			result.FailureCount++
			continue
		}
		source, err := s.createOrReactivateSource(ctx, CreateSourceInput{
			UserID:               input.UserID,
			Name:                 entry.Name,
			Type:                 entry.Type,
			URL:                  entry.FeedURL,
			FetchIntervalSeconds: DefaultSourceFetchIntervalSeconds,
			Tags:                 entry.Tags,
			Weight:               0,
		})
		if err != nil {
			result.Errors = append(result.Errors, ImportSourceError{Reference: entry.Name, Message: sourceImportErrorMessage(err)})
			result.FailureCount++
			continue
		}
		result.Sources = append(result.Sources, source)
		result.SuccessCount++
	}
	if err := s.recordImportJob(ctx, input.UserID, domain.SourceImportTypeCatalog, &result); err != nil {
		opErr = err
		return ImportSourceResult{}, opErr
	}
	span.SetAttributes(attribute.Int("source.imported", result.SuccessCount), attribute.Int("source.failed", result.FailureCount))
	return result, nil
}

func (s *SourceService) ImportURLSources(ctx context.Context, input ImportURLSourcesInput) (ImportSourceResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.import_urls",
		attribute.Int64("user.id", input.UserID),
		attribute.Int("source.requested", len(input.URLs)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return ImportSourceResult{}, opErr
	}
	importType := input.ImportType
	if importType == "" {
		importType = domain.SourceImportTypeURLs
	}
	if !importType.Valid() {
		opErr = fmt.Errorf("%w: unsupported import type", domain.ErrInvalidInput)
		return ImportSourceResult{}, opErr
	}
	urls := uniqueNonEmptyStrings(input.URLs)
	if len(urls) == 0 {
		opErr = fmt.Errorf("%w: urls must not be empty", domain.ErrInvalidInput)
		return ImportSourceResult{}, opErr
	}

	result := ImportSourceResult{RequestedCount: len(urls)}
	for _, rawURL := range urls {
		source, err := s.createOrReactivateSource(ctx, CreateSourceInput{
			UserID: input.UserID,
			URL:    rawURL,
		})
		if err != nil {
			result.Errors = append(result.Errors, ImportSourceError{Reference: rawURL, Message: sourceImportErrorMessage(err)})
			result.FailureCount++
			continue
		}
		result.Sources = append(result.Sources, source)
		result.SuccessCount++
	}
	if err := s.recordImportJob(ctx, input.UserID, importType, &result); err != nil {
		opErr = err
		return ImportSourceResult{}, opErr
	}
	span.SetAttributes(attribute.Int("source.imported", result.SuccessCount), attribute.Int("source.failed", result.FailureCount))
	return result, nil
}

func (s *SourceService) ListSourceImportJobs(ctx context.Context, input ListSourceImportJobsInput) (ListSourceImportJobsResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source_import_job.list",
		attribute.Int64("user.id", input.UserID),
		attribute.Int("limit", input.Limit),
		attribute.Int("offset", input.Offset),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.importJobRepo == nil {
		opErr = fmt.Errorf("source import job service is not configured")
		return ListSourceImportJobsResult{}, opErr
	}
	options, err := normalizeSourceImportJobListOptions(input)
	if err != nil {
		opErr = err
		return ListSourceImportJobsResult{}, opErr
	}

	result, err := s.importJobRepo.ListByUser(ctx, options)
	if err != nil {
		opErr = err
		return ListSourceImportJobsResult{}, opErr
	}
	span.SetAttributes(
		attribute.Int("source_import_job.count", len(result.Jobs)),
		attribute.Int64("source_import_job.total", result.Total),
		attribute.Int("limit.normalized", result.Limit),
		attribute.Int("offset.normalized", result.Offset),
	)
	return ListSourceImportJobsResult{
		Jobs:   result.Jobs,
		Total:  result.Total,
		Limit:  result.Limit,
		Offset: result.Offset,
	}, nil
}

func normalizeSourceImportJobListOptions(input ListSourceImportJobsInput) (domain.SourceImportJobListOptions, error) {
	if input.UserID < 1 {
		return domain.SourceImportJobListOptions{}, fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
	}
	if input.Offset < 0 {
		return domain.SourceImportJobListOptions{}, fmt.Errorf("%w: offset must be non-negative", domain.ErrInvalidInput)
	}

	limit := input.Limit
	if limit == 0 {
		limit = domain.DefaultSourceImportJobListLimit
	}
	if limit < 0 {
		return domain.SourceImportJobListOptions{}, fmt.Errorf("%w: limit must be non-negative", domain.ErrInvalidInput)
	}
	if limit > domain.MaxSourceImportJobListLimit {
		limit = domain.MaxSourceImportJobListLimit
	}

	return domain.SourceImportJobListOptions{
		UserID: input.UserID,
		Limit:  limit,
		Offset: input.Offset,
	}, nil
}

func (s *SourceService) recordImportJob(ctx context.Context, userID int64, importType domain.SourceImportType, result *ImportSourceResult) error {
	if s == nil || s.importJobRepo == nil || result == nil {
		return nil
	}
	status := domain.SourceImportStatusCompleted
	if result.FailureCount > 0 && result.SuccessCount > 0 {
		status = domain.SourceImportStatusPartial
	}
	if result.FailureCount > 0 && result.SuccessCount == 0 {
		status = domain.SourceImportStatusFailed
	}

	errorDetails := make([]domain.SourceImportJobError, 0, len(result.Errors))
	for _, item := range result.Errors {
		errorDetails = append(errorDetails, domain.SourceImportJobError{
			Reference: item.Reference,
			Message:   item.Message,
		})
	}
	job, err := s.importJobRepo.Create(ctx, domain.SourceImportJob{
		UserID:         userID,
		ImportType:     importType,
		Status:         status,
		RequestedCount: result.RequestedCount,
		SuccessCount:   result.SuccessCount,
		FailureCount:   result.FailureCount,
		ErrorDetails:   errorDetails,
	})
	if err != nil {
		return fmt.Errorf("record source import job: %w", err)
	}
	result.ImportJob = &job
	return nil
}

func (s *SourceService) UpdateSource(ctx context.Context, input UpdateSourceInput) (domain.Source, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.update",
		attribute.Int64("user.id", input.UserID),
		attribute.Int64("source.id", input.ID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.repository == nil {
		opErr = fmt.Errorf("source service is not configured")
		return domain.Source{}, opErr
	}
	if input.ID < 1 {
		opErr = fmt.Errorf("%w: source id must be positive", domain.ErrInvalidInput)
		return domain.Source{}, opErr
	}

	source, err := s.repository.GetByID(ctx, input.UserID, input.ID)
	if err != nil {
		opErr = err
		return domain.Source{}, opErr
	}
	wasActive := source.Status == domain.SourceStatusActive
	oldInterval := source.FetchIntervalSeconds
	if source.Type == domain.SourceTypeInternal && strings.HasPrefix(source.NormalizedURL, xSourcePrefix) {
		if input.Type != nil && *input.Type != source.Type {
			opErr = fmt.Errorf("%w: X 订阅的类型不可修改", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
		if input.URL != nil && strings.TrimSpace(*input.URL) != source.URL {
			opErr = fmt.Errorf("%w: 请在订阅管理中添加其他 X 账号", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
	}

	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			opErr = fmt.Errorf("%w: name must not be empty", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
		source.Name = name
	}

	if input.Type != nil {
		if !input.Type.Valid() {
			opErr = fmt.Errorf("%w: unsupported source type", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
		source.Type = *input.Type
	}

	if input.URL != nil {
		normalizedURL, _, err := NormalizeSourceURL(*input.URL)
		if err != nil {
			opErr = err
			return domain.Source{}, opErr
		}
		source.URL = strings.TrimSpace(*input.URL)
		source.NormalizedURL = normalizedURL
	}

	if input.Status != nil {
		if !input.Status.Valid() {
			opErr = fmt.Errorf("%w: unsupported source status", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
		source.Status = *input.Status
		span.SetAttributes(attribute.String("source.status", string(source.Status)))
	}

	if input.FetchIntervalSeconds != nil {
		if *input.FetchIntervalSeconds < 0 {
			opErr = fmt.Errorf("%w: fetch_interval_seconds must be non-negative", domain.ErrInvalidInput)
			return domain.Source{}, opErr
		}
		source.FetchIntervalSeconds = *input.FetchIntervalSeconds
	}

	if input.Tags != nil {
		source.Tags = normalizeTags(*input.Tags)
	}
	if input.Weight != nil {
		source.Weight = *input.Weight
	}

	if !source.IsSchedulable() {
		source.NextFetchAt = nil
	} else if source.NextFetchAt == nil || !wasActive {
		now := s.now().UTC()
		source.NextFetchAt = &now
	} else if input.FetchIntervalSeconds != nil && *input.FetchIntervalSeconds != oldInterval {
		base := s.now().UTC()
		if source.LastFetchedAt != nil {
			base = source.LastFetchedAt.UTC()
		}
		next := base.Add(time.Duration(source.FetchIntervalSeconds) * time.Second)
		source.NextFetchAt = &next
	}

	updated, err := s.repository.Update(ctx, source)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			opErr = fmt.Errorf("%w: source already exists", domain.ErrConflict)
			return domain.Source{}, opErr
		}
		opErr = err
		return domain.Source{}, opErr
	}
	return updated, nil
}

func (s *SourceService) createOrReactivateSource(ctx context.Context, input CreateSourceInput) (domain.Source, error) {
	source, err := s.CreateSource(ctx, input)
	if err == nil {
		return source, nil
	}
	if !errors.Is(err, domain.ErrConflict) {
		return domain.Source{}, err
	}

	normalizedURL, _, normalizeErr := NormalizeSourceURL(input.URL)
	if normalizeErr != nil {
		return domain.Source{}, normalizeErr
	}
	sources, listErr := s.ListSources(ctx, input.UserID)
	if listErr != nil {
		return domain.Source{}, listErr
	}
	for _, existing := range sources {
		if existing.NormalizedURL != normalizedURL {
			continue
		}
		if existing.Status == domain.SourceStatusActive {
			return existing, nil
		}
		status := domain.SourceStatusActive
		return s.UpdateSource(ctx, UpdateSourceInput{
			UserID: input.UserID,
			ID:     existing.ID,
			Status: &status,
		})
	}
	return domain.Source{}, err
}

func (s *SourceService) TestSourceURL(ctx context.Context, input SourceURLTestInput) (SourceURLTestResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.test_url",
		attribute.Int64("user.id", input.UserID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil {
		opErr = fmt.Errorf("source service is not configured")
		return SourceURLTestResult{}, opErr
	}
	if input.UserID < 1 {
		opErr = fmt.Errorf("%w: user id must be positive", domain.ErrInvalidInput)
		return SourceURLTestResult{}, opErr
	}
	rawURL := strings.TrimSpace(input.URL)
	if rawURL == "" {
		opErr = fmt.Errorf("%w: url must not be empty", domain.ErrInvalidInput)
		return SourceURLTestResult{}, opErr
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		opErr = fmt.Errorf("%w: url must be an absolute http(s) url", domain.ErrInvalidInput)
		return SourceURLTestResult{}, opErr
	}
	normalizedURL, _, normErr := NormalizeSourceURL(rawURL)
	if normErr != nil {
		opErr = normErr
		return SourceURLTestResult{}, opErr
	}

	statusCode, contentType, bodyPrefix, probeErr := s.probeSourceCatalogURL(ctx, rawURL)
	result := SourceURLTestResult{
		URL:           parsed.String(),
		Status:        statusCode,
		ContentType:   contentType,
		NormalizedURL: normalizedURL,
	}
	if probeErr != nil {
		opErr = probeErr
		return SourceURLTestResult{}, opErr
	}
	result.HealthStatus, result.HealthMessage = sourceCatalogHealthFromProbe(statusCode, contentType, bodyPrefix)
	result.FeedDetected = feedContentType(contentType) || feedBodyPrefix(bodyPrefix)
	span.SetAttributes(
		attribute.Int("http.status_code", statusCode),
		attribute.String("http.content_type", contentType),
		attribute.Bool("feed.detected", result.FeedDetected),
	)
	return result, nil
}

func (s *SourceService) TriggerFetch(ctx context.Context, input FetchSourceInput) (FetchSourceResult, error) {
	ctx, span := observability.StartSpan(ctx, "service.source.trigger_fetch",
		attribute.Int64("user.id", input.UserID),
		attribute.Int64("source.id", input.ID),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	if s == nil || s.repository == nil || s.itemRepository == nil || s.feedFetcher == nil {
		opErr = fmt.Errorf("source fetch service is not configured")
		return FetchSourceResult{}, opErr
	}
	if input.ID < 1 {
		opErr = fmt.Errorf("%w: source id must be positive", domain.ErrInvalidInput)
		return FetchSourceResult{}, opErr
	}

	source, err := s.repository.GetByID(ctx, input.UserID, input.ID)
	if err != nil {
		opErr = err
		return FetchSourceResult{}, opErr
	}
	sourceLabel := strconv.FormatInt(source.ID, 10)
	span.SetAttributes(
		attribute.String("source.name", source.Name),
		attribute.String("source.status", string(source.Status)),
	)

	startedAt := time.Now()
	fetchResult, err := s.feedFetcher.Fetch(ctx, source)
	durationMS := int(time.Since(startedAt).Milliseconds())
	if err != nil {
		_, _ = s.markFetchFailed(ctx, source, durationMS, err)
		metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "failed").Inc()
		metrics.FeedFetchesByOriginTotal.WithLabelValues("manual", "failed").Inc()
		metrics.FeedFetchDuration.Observe(time.Since(startedAt).Seconds())
		opErr = err
		return FetchSourceResult{}, opErr
	}

	var upsertResult domain.ItemUpsertResult
	itemCount := 0
	if !fetchResult.NotModified {
		upsertResult, err = s.itemRepository.UpsertMany(ctx, fetchResult.Items)
		if err != nil {
			_, _ = s.markFetchFailed(ctx, source, durationMS, err)
			metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "failed").Inc()
			metrics.FeedFetchesByOriginTotal.WithLabelValues("manual", "failed").Inc()
			metrics.FeedFetchDuration.Observe(time.Since(startedAt).Seconds())
			opErr = err
			return FetchSourceResult{}, opErr
		}
		itemCount = len(fetchResult.Items)
	}
	metrics.FeedFetchesTotal.WithLabelValues(sourceLabel, "success").Inc()
	metrics.FeedFetchesByOriginTotal.WithLabelValues("manual", "success").Inc()
	metrics.FeedFetchDuration.Observe(time.Since(startedAt).Seconds())
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "parsed").Add(float64(itemCount))
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "created").Add(float64(upsertResult.CreatedCount))
	metrics.FeedFetchItemsTotal.WithLabelValues(sourceLabel, "updated").Add(float64(upsertResult.UpdatedCount))
	span.SetAttributes(
		attribute.Bool("feed.not_modified", fetchResult.NotModified),
		attribute.Int("feed.items", itemCount),
		attribute.Int("feed.items_created", upsertResult.CreatedCount),
		attribute.Int("feed.items_updated", upsertResult.UpdatedCount),
		attribute.Int("feed.duration_ms", durationMS),
	)

	updatedSource, err := s.markFetchSucceeded(ctx, source, durationMS, itemCount, fetchResult)
	if err != nil {
		opErr = err
		return FetchSourceResult{}, opErr
	}

	return FetchSourceResult{
		Source:       updatedSource,
		ItemCount:    itemCount,
		CreatedCount: upsertResult.CreatedCount,
		UpdatedCount: upsertResult.UpdatedCount,
	}, nil
}

func (s *SourceService) markFetchSucceeded(ctx context.Context, source domain.Source, durationMS int, itemCount int, fetchResult domain.FeedFetchResult) (domain.Source, error) {
	fetchedAt := s.now().UTC()
	source.LastFetchedAt = &fetchedAt
	source.LastFetchStatus = domain.SourceLastFetchStatusSuccess
	source.LastFetchError = ""
	source.LastFetchDurationMS = &durationMS
	source.LastFetchItemCount = &itemCount
	source.ETag = fetchResult.ETag
	source.LastModified = fetchResult.LastModified
	source.NextFetchAt = nextScheduledFetchAt(source, fetchedAt)
	return s.repository.UpdateFetchResult(ctx, source)
}

func (s *SourceService) markFetchFailed(ctx context.Context, source domain.Source, durationMS int, err error) (domain.Source, error) {
	fetchedAt := s.now().UTC()
	itemCount := 0
	source.LastFetchedAt = &fetchedAt
	source.LastFetchStatus = domain.SourceLastFetchStatusFailed
	source.LastFetchError = truncateError(err.Error(), 2000)
	source.LastFetchDurationMS = &durationMS
	source.LastFetchItemCount = &itemCount
	source.NextFetchAt = nextScheduledFetchAt(source, fetchedAt)
	return s.repository.UpdateFetchResult(ctx, source)
}

func nextScheduledFetchAt(source domain.Source, fetchedAt time.Time) *time.Time {
	if !source.IsSchedulable() {
		return nil
	}
	next := fetchedAt.UTC().Add(time.Duration(source.FetchIntervalSeconds) * time.Second)
	return &next
}

func NormalizeSourceURL(rawURL string) (normalized string, host string, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", fmt.Errorf("%w: url must not be empty", domain.ErrInvalidInput)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("%w: invalid url", domain.ErrInvalidInput)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", "", fmt.Errorf("%w: url scheme must be http or https", domain.ErrInvalidInput)
	}
	if parsed.Host == "" {
		return "", "", fmt.Errorf("%w: url host is required", domain.ErrInvalidInput)
	}

	host = parsed.Hostname()
	if host == "" {
		return "", "", fmt.Errorf("%w: url host is required", domain.ErrInvalidInput)
	}
	if port := parsed.Port(); port != "" {
		if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
			parsed.Host = host
		} else {
			parsed.Host = net.JoinHostPort(host, port)
		}
	}

	if parsed.Path == "/" {
		parsed.Path = ""
	}
	return parsed.String(), host, nil
}

func normalizeTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	normalized := make([]string, 0, len(tags))
	for _, tag := range tags {
		value := strings.TrimSpace(tag)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func uniquePositiveIDs(values []int64) []int64 {
	seen := make(map[int64]struct{}, len(values))
	normalized := make([]int64, 0, len(values))
	for _, value := range values {
		if value < 1 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func uniqueNonEmptyStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	normalized := make([]string, 0, len(values))
	for _, rawValue := range values {
		value := strings.TrimSpace(rawValue)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	return normalized
}

func sourceImportErrorMessage(err error) string {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		return "invalid source input"
	case errors.Is(err, domain.ErrConflict):
		return "source already exists"
	case errors.Is(err, domain.ErrNotFound):
		return "source not found"
	default:
		return err.Error()
	}
}

func truncateError(value string, maxLength int) string {
	value = strings.ToValidUTF8(value, "")
	if maxLength < 1 || len(value) <= maxLength {
		return value
	}
	end := 0
	for end < len(value) {
		_, size := utf8.DecodeRuneInString(value[end:])
		if size == 0 || end+size > maxLength {
			break
		}
		end += size
	}
	return value[:end]
}
