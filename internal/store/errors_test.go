package store

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BonfireTrunk/lorvik/internal/domain"
)

func TestAUniqueViolationNamesAFieldPeopleKnowOrNone(t *testing.T) {
	t.Parallel()
	for constraint, want := range map[string]string{
		"agents_name_key":         "name",
		"projects_slug_key":       "slug",
		"identities_provider_key": "",
		"tokens_hash_key":         "",
		"memberships_pkey":        "",
	} {
		err := wrap("insert", &pgconn.PgError{Code: pgUniqueViolation, ConstraintName: constraint})
		ve, ok := errors.AsType[*domain.ValidationError](err)
		if !ok || ve.Field != want || ve.Constraint != constraint {
			t.Errorf("%s: error = %+v, want field %q and the constraint kept for the service", constraint, ve, want)
		}
	}
}
