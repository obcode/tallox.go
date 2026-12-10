package domain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/obcode/tallox.go/internal/auth"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// Service accounts: another system that fetches exports from Tallox — the ZPA's timetabling,
// which takes a semester's plan over (decided 2026-12-10). Asked for as "a technical account with
// a long-lived token, read-only, for the export only".
//
// Not a person, but a person row (migration 20261210100000 says why), and everything that makes
// it not a person is enforced below this package as well as in it: the browser door refuses it,
// the token door builds an actor without roles, the policy confines that actor to EXPORT and
// PUBLIC, and the database refuses roles, memberships, assignments and any other token for it.
// This service is the administration: an administrator in a browser session creates the account,
// mints its tokens and revokes them — the account itself can do none of that, because a token
// that could mint its successor would never expire.

// NoExpiry is the expiry of a token that does not expire: a service account's, unless the
// administrator gives it an end (decided 2026-12-10 — another system cannot be asked to sign in
// again, and a yearly renewal is a date nobody keeps). A date rather than NULL because expires_at
// and PersonalAccessToken.expiresAt have always been non-null; the year 9999 is "never" to every
// comparison in the code, and the GUI and the nightly report say "unbefristet". Midnight UTC
// rather than the last second of the year: the API renders times in Europe/Berlin, and 23:59:59Z
// became "10000-01-01T00:59:59+01:00", which no RFC 3339 parser reads. Such a token ends
// by revocation or by switching the account off, and the report lists it every night.
var NoExpiry = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// NeverExpires reports whether an expiry is NoExpiry (or later).
func NeverExpires(expiresAt time.Time) bool { return expiresAt.Year() >= NoExpiry.Year() }

// ServiceAccountScope is the one scope a service account's token carries.
var ServiceAccountScope = policy.Scope{Area: policy.ScopeAreaExport, Verb: policy.ScopeVerbRead}

var (
	// ErrNoServiceAccountName refuses an empty name.
	ErrNoServiceAccountName = errors.New("a service account needs a name")
	// ErrServiceAccountExists refuses a second account of the same name.
	ErrServiceAccountExists = errors.New("a service account of that name exists already")
	// ErrNoSuchServiceAccount is an id that names no service account — also a person's id.
	ErrNoSuchServiceAccount = errors.New("no such service account")
)

// ServiceAccount is another system with tokens of its own.
type ServiceAccount struct {
	ID        uuid.UUID
	Name      string
	Active    bool
	CreatedAt time.Time
}

// ServiceAccountStore is the persistence behind the service accounts. Implemented by
// store.Tokens beside the person tokens, whose rows they share.
type ServiceAccountStore interface {
	// CreateServiceAccount returns ErrServiceAccountExists for a name already taken.
	CreateServiceAccount(ctx context.Context, id uuid.UUID, name string) (ServiceAccount, error)
	ServiceAccounts(ctx context.Context) ([]ServiceAccount, error)
	// ServiceAccountByID answers (nil, nil) for an id that names no service account.
	ServiceAccountByID(ctx context.Context, id uuid.UUID) (*ServiceAccount, error)
	// SetServiceAccountActive answers (nil, nil) like ServiceAccountByID.
	SetServiceAccountActive(ctx context.Context, id uuid.UUID, active bool) (*ServiceAccount, error)
	// RevokeServiceAccountToken returns ErrNoSuchToken for a token that does not exist and for one
	// that belongs to a person.
	RevokeServiceAccountToken(ctx context.Context, tokenID string) (TokenRecord, error)
}

// ServiceAccountService administers the service accounts.
type ServiceAccountService struct {
	accounts ServiceAccountStore
	tokens   TokenStore
	now      func() time.Time
}

// NewServiceAccountService builds the service over the two stores — in production one
// store.Tokens serving both.
func NewServiceAccountService(accounts ServiceAccountStore, tokens TokenStore,
	now func() time.Time) *ServiceAccountService {
	if now == nil {
		now = time.Now
	}
	return &ServiceAccountService{accounts: accounts, tokens: tokens, now: now}
}

// administer is the gate of every method: an administrator, in a browser session. The same rule
// as for people (policy.MayAdministerPeople), because handing a system a credential is granting
// access, and that stays tied to a sign-in.
func administer(actor principal.Actor) error {
	if !actor.Authenticated() {
		return ErrNotAuthenticated
	}
	if !policy.MayReadInteractiveOnly(actor) {
		return ErrInteractiveOnly
	}
	if !policy.MayAdministerPeople(actor) {
		return ErrNotAdministrator
	}
	return nil
}

// Accounts lists every service account.
func (s *ServiceAccountService) Accounts(ctx context.Context, actor principal.Actor) ([]ServiceAccount, error) {
	if err := administer(actor); err != nil {
		return nil, err
	}
	return s.accounts.ServiceAccounts(ctx)
}

// Tokens lists one account's tokens, newest first, revoked and expired ones included.
func (s *ServiceAccountService) Tokens(ctx context.Context, actor principal.Actor,
	accountID uuid.UUID) ([]TokenRecord, error) {
	if err := administer(actor); err != nil {
		return nil, err
	}
	return s.tokens.TokensOfOwner(ctx, accountID)
}

// Create creates an account.
func (s *ServiceAccountService) Create(ctx context.Context, actor principal.Actor,
	name string) (ServiceAccount, error) {
	if err := administer(actor); err != nil {
		return ServiceAccount{}, err
	}
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return ServiceAccount{}, ErrNoServiceAccountName
	case len([]rune(name)) > MaxNameLength:
		return ServiceAccount{}, ErrNameTooLong
	}
	return s.accounts.CreateServiceAccount(ctx, uuid.New(), name)
}

// SetActive switches an account's tokens off or on as a whole.
func (s *ServiceAccountService) SetActive(ctx context.Context, actor principal.Actor,
	id uuid.UUID, active bool) (ServiceAccount, error) {
	if err := administer(actor); err != nil {
		return ServiceAccount{}, err
	}
	account, err := s.accounts.SetServiceAccountActive(ctx, id, active)
	if err != nil {
		return ServiceAccount{}, err
	}
	if account == nil {
		return ServiceAccount{}, ErrNoSuchServiceAccount
	}
	return *account, nil
}

// CreateToken mints a token for an account: EXPORT:READ, never full reach, and no expiry unless
// the administrator gives it a number of days. The secret is in the result and nowhere else.
func (s *ServiceAccountService) CreateToken(ctx context.Context, actor principal.Actor,
	accountID uuid.UUID, description string, expiresInDays *int) (CreatedToken, error) {
	if err := administer(actor); err != nil {
		return CreatedToken{}, err
	}

	description = strings.TrimSpace(description)
	switch {
	case description == "":
		return CreatedToken{}, ErrNoDescription
	case len([]rune(description)) > MaxDescriptionLength:
		return CreatedToken{}, ErrDescriptionTooLong
	}

	expiresAt := NoExpiry
	if expiresInDays != nil {
		days := *expiresInDays
		if days < MinTokenDays || days > MaxTokenDays {
			return CreatedToken{}, ErrLifetimeOutOfRange
		}
		expiresAt = s.now().AddDate(0, 0, days)
	}

	account, err := s.accounts.ServiceAccountByID(ctx, accountID)
	if err != nil {
		return CreatedToken{}, err
	}
	if account == nil {
		return CreatedToken{}, ErrNoSuchServiceAccount
	}

	minted, err := auth.Mint()
	if err != nil {
		return CreatedToken{}, fmt.Errorf("cannot generate a token: %w", err)
	}
	record, err := s.tokens.CreateToken(ctx, minted.ID, account.ID, minted.SecretHash, description,
		[]string{ServiceAccountScope.String()}, false, expiresAt)
	if err != nil {
		return CreatedToken{}, fmt.Errorf("cannot store the token: %w", err)
	}
	return CreatedToken{Record: record, Plaintext: minted.Plaintext}, nil
}

// RevokeToken withdraws one of a service account's tokens. A person's token is refused like one
// that does not exist: those are their owner's to revoke.
func (s *ServiceAccountService) RevokeToken(ctx context.Context, actor principal.Actor,
	tokenID string) (TokenRecord, error) {
	if err := administer(actor); err != nil {
		return TokenRecord{}, err
	}
	return s.accounts.RevokeServiceAccountToken(ctx, tokenID)
}
