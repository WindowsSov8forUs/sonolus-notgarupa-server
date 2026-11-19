package bestdori

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Accounts: who a Bestdori login is. GarupaEditor signs in to Bestdori and
// sends its session with an upload; the server asks Bestdori's
// /api/user/me, as Bestdori's own front end does, which account the session
// belongs to. The session is only sent there, never kept.

// Account is a signed-in Bestdori account.
type Account struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

var (
	// ErrLoginExpired is a session Bestdori does not accept (signed out or
	// expired): /api/user/me answers {"result": false}.
	ErrLoginExpired = errors.New("the Bestdori login is not valid")
	// ErrUnavailable is Bestdori not answering as expected: unreachable, a
	// timeout, an error status or a response that is not the account JSON.
	ErrUnavailable = errors.New("Bestdori is unavailable")
)

// MeURL is the account endpoint.
const MeURL = Root + "/api/user/me"

// Me returns the account of a Bestdori session: the Cookie header value
// that Bestdori's /api/user/login set. The error wraps ErrLoginExpired or
// ErrUnavailable.
func (c *Client) Me(ctx context.Context, session string) (Account, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, MeURL, nil)
	if err != nil {
		return Account{}, err
	}
	req.Header.Set("User-Agent", "NotGarupa-Server")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", session)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Account{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Account{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		return Account{}, fmt.Errorf("%w: HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	return parseMe(body)
}

// parseMe reads an /api/user/me response: {"result": true, "username": …,
// "nickname": …} for a signed-in account, {"result": false, "code": …}
// otherwise.
func parseMe(body []byte) (Account, error) {
	var me struct {
		Result   *bool   `json:"result"`
		Code     string  `json:"code"`
		Username string  `json:"username"`
		Nickname *string `json:"nickname"`
	}
	if err := json.Unmarshal(body, &me); err != nil || me.Result == nil {
		return Account{}, fmt.Errorf("%w: the account response is not the expected JSON", ErrUnavailable)
	}
	if !*me.Result {
		return Account{}, fmt.Errorf("%w (%s)", ErrLoginExpired, me.Code)
	}
	if me.Username == "" {
		return Account{}, fmt.Errorf("%w: the account response has no username", ErrUnavailable)
	}
	account := Account{Username: me.Username}
	if me.Nickname != nil {
		account.Nickname = *me.Nickname
	}
	return account, nil
}
