package graph

import (
	"context"
	"errors"
	"fmt"

	"github.com/obcode/tallox.go/graph/model"
	"github.com/obcode/tallox.go/internal/domain"
	"github.com/obcode/tallox.go/internal/policy"
	"github.com/obcode/tallox.go/internal/principal"
)

// serviceAccountModel reshapes an account with its tokens. The tokens are read eagerly: there
// are a handful of accounts with a handful of tokens each, and the screen shows all of them.
func (r *Resolver) serviceAccountModel(ctx context.Context, account domain.ServiceAccount) (*model.ServiceAccount, error) {
	tokens, err := r.Services.Tokens(ctx, principal.From(ctx), account.ID)
	if err != nil {
		return nil, serviceAccountFacing(err)
	}
	out := &model.ServiceAccount{
		ID:        account.ID.String(),
		Name:      account.Name,
		Active:    account.Active,
		CreatedAt: account.CreatedAt,
		Tokens:    make([]*model.PersonalAccessToken, 0, len(tokens)),
	}
	for _, t := range tokens {
		out.Tokens = append(out.Tokens, tokenModel(t))
	}
	return out, nil
}

// serviceAccountFacing decides what an administrator is told. The token refusals are the token
// screen's, the administration ones the people screen's, and what is left is generic.
func serviceAccountFacing(err error) error {
	switch {
	case errors.Is(err, domain.ErrNoServiceAccountName):
		return refusal("SERVICE_ACCOUNT_NAME_REQUIRED",
			"Bitte einen Namen angeben, an dem das technische Konto später wiederzuerkennen ist.")
	case errors.Is(err, domain.ErrNameTooLong):
		return refusal("NAME_TOO_LONG",
			fmt.Sprintf("Der Name darf höchstens %d Zeichen lang sein.", domain.MaxNameLength))
	case errors.Is(err, domain.ErrServiceAccountExists):
		return refusal("SERVICE_ACCOUNT_EXISTS",
			"Ein technisches Konto mit diesem Namen gibt es bereits.")
	case errors.Is(err, domain.ErrNoSuchServiceAccount):
		return refusal("SERVICE_ACCOUNT_NOT_FOUND", "Dieses technische Konto gibt es nicht.")
	case errors.Is(err, domain.ErrNotAdministrator):
		return refusal("FORBIDDEN", policy.AdminReason)
	default:
		return userFacing(err)
	}
}
