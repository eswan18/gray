package signin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// refreshTokens spends t's refresh token at id's token endpoint, the one
// this run's /config names, as the public client, and returns the new
// sign-in. The answer must be a Bearer token response; a missing refresh
// token is allowed (the new sign-in then ends with its access token), since
// the old one is spent whatever the answer holds. ExpiresAt counts from
// issued, a time taken before the request was sent.
//
// An answer with a problem (readTokenAnswer) but usable tokens, a refresh
// token among them, is not thrown away, since the old refresh token is
// spent: the new sign-in is returned with its access token taken as expired
// (ExpiresAt is issued), with a *partialAnswerError saying what is wrong.
func refreshTokens(ctx context.Context, hc *http.Client, id Identity, t store.Tokens, issued time.Time) (store.Tokens, error) {
	endpoint := id.TokenEndpoint()
	a, err := postForm(ctx, hc, endpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {t.Refresh.Reveal()},
		"client_id":     {id.ClientID},
	}, t.Refresh.Reveal(), t.Access.Reveal())
	if err != nil {
		return store.Tokens{}, err
	}
	ta, err := readTokenAnswer(a, t.Refresh.Reveal(), t.Access.Reveal())
	if err != nil {
		return store.Tokens{}, err
	}
	if ta.problem != "" && ta.refresh == "" {
		return store.Tokens{}, &TokenEndpointError{Status: a.status, Reason: ta.problem}
	}
	scope := t.Scope
	if ta.hasScope {
		scope = ta.scope
	}
	next := store.Tokens{
		Access:    store.NewSecret(ta.access),
		Refresh:   store.NewSecret(ta.refresh),
		ExpiresAt: issued.Add(time.Duration(ta.expiresIn) * time.Second),
		Scope:     scope,
		ClientID:  id.ClientID,
		TokenURL:  endpoint,
	}
	if ta.problem != "" {
		return next, &partialAnswerError{err: &TokenEndpointError{Status: a.status, Reason: ta.problem}}
	}
	return next, nil
}

// partialAnswerError is a refresh answered with a problem whose new tokens
// are usable all the same (refreshTokens).
type partialAnswerError struct{ err *TokenEndpointError }

func (e *partialAnswerError) Error() string { return e.err.Error() }
func (e *partialAnswerError) Unwrap() error { return e.err }

// outcomeUnknown reports whether a failed refresh may have been applied
// at identity, spending the refresh token: the request was sent and no
// answer was read (lost, cut off, or too late); a success gray could not
// use; or a 5xx that is not identity's own error, such as a proxy's 502 or
// 504 after identity had answered it. Identity's own errors (an OAuth
// error code in its JSON), redirects and 4xx answers come before anything
// is spent.
func outcomeUnknown(err error) bool {
	var na *NoAnswerError
	if errors.As(err, &na) {
		return na.Sent
	}
	var te *TokenEndpointError
	if errors.As(err, &te) {
		return te.Status == http.StatusOK || (te.Status >= 500 && te.Code == "")
	}
	return false
}
