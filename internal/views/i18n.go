package views

import (
	"context"

	"kuldeep/internal/i18n"
)

// pageLang is the HTML lang attribute for the request's language.
func pageLang(ctx context.Context) string {
	return i18n.Lang(ctx)
}
