package repository

import (
	"context"
	"messagefeed/internal/domain"

	"gorm.io/gorm"
)

func (r *AgentRepository) EnqueueSlackInbound(ctx context.Context, inbound domain.AgentInboundMessage, session domain.AgentSession, turn domain.AgentTurn, entry domain.AgentTranscriptEntry) (domain.AgentInboundMessage, domain.AgentSession, domain.AgentTurn, error) {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		store := NewAgentRepository(tx)
		registered, created, err := store.CreateInboundMessage(ctx, inbound)
		if err != nil || !created {
			inbound, session, turn = registered, domain.AgentSession{}, domain.AgentTurn{}
			return err
		}
		inbound = registered
		session, err = store.GetOrCreateSession(ctx, session)
		if err != nil {
			return err
		}
		turn.InboundMessageID, turn.SessionID = inbound.ID, session.ID
		turn, err = store.CreateTurn(ctx, turn)
		if err != nil {
			return err
		}
		entry.SessionID, entry.TurnID = session.ID, turn.ID
		_, err = store.AppendTranscriptEntry(ctx, entry)
		return err
	})
	if err != nil {
		return domain.AgentInboundMessage{}, domain.AgentSession{}, domain.AgentTurn{}, err
	}
	return inbound, session, turn, nil
}

func (r *AgentRepository) CreateAgentTurnWithTranscript(ctx context.Context, turn domain.AgentTurn, entry domain.AgentTranscriptEntry) (domain.AgentTurn, domain.AgentTranscriptEntry, error) {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		store := NewAgentRepository(tx)
		var err error
		turn, err = store.CreateTurn(ctx, turn)
		if err != nil {
			return err
		}
		entry.TurnID = turn.ID
		entry, err = store.AppendTranscriptEntry(ctx, entry)
		return err
	})
	if err != nil {
		return domain.AgentTurn{}, domain.AgentTranscriptEntry{}, err
	}
	return turn, entry, nil
}
