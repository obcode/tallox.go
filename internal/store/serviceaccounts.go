package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/obcode/tallox.go/internal/domain"
)

// The service accounts live beside the person tokens: their rows are person and
// personal_access_token rows, and the tokens are listed and minted by the same queries.

var _ domain.ServiceAccountStore = (*Tokens)(nil)

// CreateServiceAccount inserts the account. A name already taken is the unique index on
// lower(name), mapped here so that the driver's text never reaches a caller.
func (t *Tokens) CreateServiceAccount(ctx context.Context, id uuid.UUID, name string) (domain.ServiceAccount, error) {
	row, err := t.q.CreateServiceAccount(ctx, CreateServiceAccountParams{ID: id, Name: name})
	if isUniqueViolation(err) {
		return domain.ServiceAccount{}, domain.ErrServiceAccountExists
	}
	if err != nil {
		return domain.ServiceAccount{}, fmt.Errorf("cannot create the service account: %w", err)
	}
	return domain.ServiceAccount(row), nil
}

// ServiceAccounts lists every service account by name.
func (t *Tokens) ServiceAccounts(ctx context.Context) ([]domain.ServiceAccount, error) {
	rows, err := t.q.ListServiceAccounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot list the service accounts: %w", err)
	}
	out := make([]domain.ServiceAccount, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.ServiceAccount(row))
	}
	return out, nil
}

// ServiceAccountByID answers (nil, nil) for an id that names no service account, a person's
// included.
func (t *Tokens) ServiceAccountByID(ctx context.Context, id uuid.UUID) (*domain.ServiceAccount, error) {
	row, err := t.q.ServiceAccountByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the service account: %w", err)
	}
	account := domain.ServiceAccount(row)
	return &account, nil
}

// SetServiceAccountActive switches the account on or off; (nil, nil) like ServiceAccountByID.
func (t *Tokens) SetServiceAccountActive(ctx context.Context, id uuid.UUID, active bool) (*domain.ServiceAccount, error) {
	row, err := t.q.SetServiceAccountActive(ctx, SetServiceAccountActiveParams{ID: id, Active: active})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot change the service account: %w", err)
	}
	account := domain.ServiceAccount(row)
	return &account, nil
}

// RevokeServiceAccountToken withdraws a service account's token. A token that does not exist and
// one that belongs to a person are the same empty result — see the query.
func (t *Tokens) RevokeServiceAccountToken(ctx context.Context, tokenID string) (domain.TokenRecord, error) {
	row, err := t.q.RevokeServiceAccountToken(ctx, tokenID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TokenRecord{}, domain.ErrNoSuchToken
	}
	if err != nil {
		return domain.TokenRecord{}, fmt.Errorf("cannot revoke the token: %w", err)
	}
	return domain.TokenRecord{
		ID:          row.TokenID,
		Description: row.Description,
		Scopes:      row.Scopes,
		FullReach:   row.FullReach,
		CreatedAt:   row.CreatedAt,
		ExpiresAt:   row.ExpiresAt,
		LastUsedAt:  nullableTime(row.LastUsedAt),
		RevokedAt:   nullableTime(row.RevokedAt),
	}, nil
}
