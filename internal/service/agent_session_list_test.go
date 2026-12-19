package service

import (
	"context"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type fakeAgentSessionPrimaryRepository struct {
	*fakeAgentProgressRepository
	accounts        []domain.ExternalAccount
	sessions        []domain.AgentSession
	nextAccountID   int64
	nextSessionID   int64
	ensureCalls     int
	getOrCreateCall int
}

func (r *fakeAgentSessionPrimaryRepository) ListExternalAccounts(_ context.Context, userID int64) ([]domain.ExternalAccount, error) {
	out := make([]domain.ExternalAccount, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.UserID == userID {
			out = append(out, account)
		}
	}
	return out, nil
}

func (r *fakeAgentSessionPrimaryRepository) ListAgentSessions(_ context.Context, userID int64) ([]domain.AgentSession, error) {
	out := make([]domain.AgentSession, 0, len(r.sessions))
	for _, session := range r.sessions {
		if session.UserID == userID {
			out = append(out, session)
		}
	}
	return out, nil
}

func (r *fakeAgentSessionPrimaryRepository) EnsureExternalAccount(_ context.Context, account domain.ExternalAccount) (domain.ExternalAccount, error) {
	r.ensureCalls++
	for _, existing := range r.accounts {
		if existing.UserID == account.UserID && existing.Provider == account.Provider && existing.AgentID == account.AgentID && existing.ExternalUserID == account.ExternalUserID {
			return existing, nil
		}
	}
	if r.nextAccountID == 0 {
		r.nextAccountID = 100
	}
	r.nextAccountID++
	account.ID = r.nextAccountID
	r.accounts = append(r.accounts, account)
	return account, nil
}

func (r *fakeAgentSessionPrimaryRepository) GetOrCreateSession(_ context.Context, session domain.AgentSession) (domain.AgentSession, error) {
	r.getOrCreateCall++
	for _, existing := range r.sessions {
		if existing.UserID == session.UserID && existing.ChannelSessionKey == session.ChannelSessionKey {
			return existing, nil
		}
	}
	if r.nextSessionID == 0 {
		r.nextSessionID = 200
	}
	r.nextSessionID++
	session.ID = r.nextSessionID
	r.sessions = append(r.sessions, session)
	return session, nil
}

func TestAgentSessionListSessionsCreatesPrimarySessionForNewUser(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	repo := &fakeAgentSessionPrimaryRepository{fakeAgentProgressRepository: &fakeAgentProgressRepository{}}
	svc := NewAgentSessionService(repo, WithAgentSessionNow(func() time.Time { return now }))
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 9, DisplayName: "aron"}}

	result, err := svc.ListSessions(context.Background(), auth)
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(result.Sessions) != 1 {
		t.Fatalf("sessions = %+v, want 1 primary session", result.Sessions)
	}
	primary := result.Sessions[0]
	if !primary.IsPrimary || primary.Title != "主会话" || primary.ChannelSessionKey != "primary:user:9" || primary.Status != string(domain.AgentSessionStatusActive) {
		t.Fatalf("primary session = %+v", primary)
	}
	if len(result.Accounts) != 1 || result.Accounts[0].Provider != domain.AgentProviderWeb || result.Accounts[0].AgentID != "assistant" || result.Accounts[0].ExternalUserID != "user:9" {
		t.Fatalf("accounts = %+v", result.Accounts)
	}
	if repo.ensureCalls != 1 || repo.getOrCreateCall != 1 {
		t.Fatalf("ensure=%d getOrCreate=%d, want 1/1", repo.ensureCalls, repo.getOrCreateCall)
	}
}

func TestAgentSessionListSessionsAddsPrimaryWhenOnlyManualSessionExists(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	account := domain.ExternalAccount{
		ID: 50, UserID: 9, Provider: domain.AgentProviderWeb, CorpID: domain.AgentProviderWeb,
		AgentID: "assistant", ExternalUserID: "user:9", BindingStatus: domain.ExternalAccountBindingStatusActive,
	}
	manual := domain.AgentSession{
		ID: 167, UserID: 9, ExternalAccountID: 50, Provider: domain.AgentProviderWeb,
		ChannelSessionKey: "web:assistant:user:9:manual:fb96414eb6a62434",
		Status:            domain.AgentSessionStatusActive, Title: "hi",
		StartedAt: now.Add(-time.Hour), LastActiveAt: now.Add(-time.Minute),
		CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Minute),
	}
	repo := &fakeAgentSessionPrimaryRepository{
		fakeAgentProgressRepository: &fakeAgentProgressRepository{},
		accounts:                    []domain.ExternalAccount{account},
		sessions:                    []domain.AgentSession{manual},
	}
	svc := NewAgentSessionService(repo, WithAgentSessionNow(func() time.Time { return now }))
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 9, DisplayName: "aron"}}

	result, err := svc.ListSessions(context.Background(), auth)
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(result.Sessions) != 2 {
		t.Fatalf("sessions = %+v, want primary and manual", result.Sessions)
	}
	if !result.Sessions[0].IsPrimary || result.Sessions[0].Title != "主会话" {
		t.Fatalf("first session = %+v, want primary", result.Sessions[0])
	}
	if result.Sessions[1].ID != 167 || result.Sessions[1].IsPrimary {
		t.Fatalf("manual session = %+v", result.Sessions[1])
	}
	if len(result.Accounts) != 1 || result.Accounts[0].ID != 50 {
		t.Fatalf("accounts = %+v, want existing web account only", result.Accounts)
	}
	if repo.ensureCalls != 1 || repo.getOrCreateCall != 1 {
		t.Fatalf("ensure=%d getOrCreate=%d, want 1/1", repo.ensureCalls, repo.getOrCreateCall)
	}
}
