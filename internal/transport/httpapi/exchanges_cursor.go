package httpapi

import (
	"encoding/base64"
	"encoding/json"

	"github.com/myco-ai/myco/internal/domain"
)

// This opaque position is not a credential. Every page rechecks the caller's
// current scope and wake visibility. No message body or token is encoded.
type exchangeCursor struct {
	Version int    `json:"v"`
	A       string `json:"a"`
	B       string `json:"b"`
	Since   int64  `json:"since"`
	Until   int64  `json:"until"`
	At      int64  `json:"at"`
	ID      string `json:"id"`
}

func readExchangeCursor(raw string, a, b string, since, now int64) (exchangeCursor, error) {
	p := exchangeCursor{Version: 1, A: a, B: b, Since: since, Until: now}
	if raw == "" {
		return p, nil
	}
	bad := func() (exchangeCursor, error) {
		return exchangeCursor{}, domain.Errf(domain.CodeInvalidArgument, "invalid exchange cursor; restart from updated_since")
	}
	if len(raw) > 4096 {
		return bad()
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return bad()
	}
	p = exchangeCursor{}
	if json.Unmarshal(data, &p) != nil || p.Version != 1 || p.A != a || p.B != b || p.Since != since || p.ID == "" || p.At <= since || p.At > p.Until || p.Until > now {
		return bad()
	}
	return p, nil
}

func (p exchangeCursor) next(last *domain.Message) string {
	p.At, p.ID = domain.ExchangeChangeTime(last), last.ID
	data, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(data)
}
