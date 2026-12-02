package schemacheck

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The collation: rule. The filter's cost model bounds the time of what a
// user's filter compares, and that bound holds only where text comparison
// is bounded: the filter rebuilds every ordering of text with COLLATE "C",
// and prices equality of text as a byte comparison. That is a second line;
// this rule is the first. Under glibc's locales, strcoll is quadratic on a
// letter followed by characters it ignores: one comparison of a
// 20,000-character description took 40 s, past the statement timeout and
// past pg_terminate_backend. So the database's default collation must be
// one whose comparisons are bounded, and so must every column's in gray and
// api, and every such column's must be deterministic, or equality is not a
// byte comparison.

// boundedLibcLocales are the libc locales whose strcoll is a byte
// comparison, by the name pg_database and pg_collation record.
var boundedLibcLocales = map[string]bool{"C": true, "POSIX": true, "C.UTF-8": true, "C.utf8": true}

// boundedCollation reports whether text compares in time bounded by its
// length under a collation of provider, as pg_database.datlocprovider and
// pg_collation.collprovider spell it, whose libc locale is collate: the
// builtin provider (b) and ICU (i) with any locale, and libc (c) only with
// C, POSIX or C.UTF-8.
func boundedCollation(provider, collate string) bool {
	switch provider {
	case "b", "i":
		return true
	case "c":
		return boundedLibcLocales[collate]
	}
	return false
}

// providerName names a provider in a message.
func providerName(provider string) string {
	switch provider {
	case "b":
		return "builtin"
	case "i":
		return "icu"
	case "c":
		return "libc"
	}
	return fmt.Sprintf("provider %q", provider)
}

// unboundedWhy ends each collation: problem.
const unboundedWhy = "the time of a text comparison cannot be bounded under it " +
	"(only the builtin and icu providers, and libc with C, POSIX or C.UTF-8, are)"

// checkCollation reports a database whose default collation is not
// bounded, and any column in gray or api whose collation is not bounded or
// is nondeterministic.
func checkCollation(ctx context.Context, q Querier) ([]string, error) {
	type database struct {
		Provider, Collate, Locale string
	}
	dbs, err := collect(ctx, q, pgx.RowToStructByPos[database], `
		SELECT datlocprovider::pg_catalog.text, datcollate, coalesce(datlocale, '')
		FROM pg_catalog.pg_database WHERE datname = pg_catalog.current_database()`)
	if err != nil {
		return nil, err
	}
	if len(dbs) != 1 {
		return nil, fmt.Errorf("found %d rows for the current database", len(dbs))
	}
	var problems []string
	if d := dbs[0]; !boundedCollation(d.Provider, d.Collate) {
		problems = append(problems, fmt.Sprintf("collation: the database's default collation is %s %s; %s",
			providerName(d.Provider), localeOf(d.Provider, d.Collate, d.Locale), unboundedWhy))
	}

	type column struct {
		Column, Collation, Provider, Collate, Locale string
		Deterministic                                bool
	}
	columns, err := collect(ctx, q, pgx.RowToStructByPos[column], `
		SELECT pg_catalog.format('%I.%I.%I', n.nspname, c.relname, a.attname),
		       pg_catalog.format('%I.%I', cn.nspname, co.collname),
		       co.collprovider::pg_catalog.text, coalesce(co.collcollate, ''), coalesce(co.colllocale, ''),
		       co.collisdeterministic
		FROM pg_catalog.pg_attribute a
		JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_catalog.pg_collation co ON co.oid = a.attcollation
		JOIN pg_catalog.pg_namespace cn ON cn.oid = co.collnamespace
		WHERE n.nspname IN ('gray', 'api') AND a.attnum > 0 AND NOT a.attisdropped
		  AND co.collprovider <> 'd'
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for _, c := range columns {
		if !boundedCollation(c.Provider, c.Collate) {
			problems = append(problems, fmt.Sprintf("collation: column %s has collation %s, %s %s; %s",
				c.Column, c.Collation, providerName(c.Provider), localeOf(c.Provider, c.Collate, c.Locale), unboundedWhy))
		}
		if !c.Deterministic {
			problems = append(problems, fmt.Sprintf("collation: column %s has collation %s, which is "+
				"nondeterministic; the filter prices equality of text as a byte comparison", c.Column, c.Collation))
		}
	}
	return problems, nil
}

// localeOf is the locale a collation of provider is named by: libc's
// collate, or the builtin or ICU locale.
func localeOf(provider, collate, locale string) string {
	if provider == "c" {
		return fmt.Sprintf("%q", collate)
	}
	return fmt.Sprintf("%q", locale)
}
