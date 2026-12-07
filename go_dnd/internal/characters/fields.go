package characters

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// fields is a request body: which keys it sets, as raw JSON.
type fields map[string]json.RawMessage

func readFields(r *http.Request, allowed ...string) (fields, error) {
	var f fields
	if err := json.NewDecoder(r.Body).Decode(&f); err != nil || f == nil {
		return nil, httpx.Unprocessable("The body must be a JSON object")
	}
	var unknown []string
	for key := range f {
		found := false
		for _, a := range allowed {
			found = found || a == key
		}
		if !found {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		return nil, httpx.Unprocessable("%s: extra fields not permitted", strings.Join(unknown, ", "))
	}
	return f, nil
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// decode reads f[key] into dst when present. Present and null is an error unless nullable.
func (f fields) decode(key string, dst any, nullable bool) (bool, error) {
	raw, ok := f[key]
	if !ok {
		return false, nil
	}
	if isNull(raw) && !nullable {
		return true, httpx.Unprocessable("%s can't be null", key)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return true, httpx.Unprocessable("%s: %v", key, err)
	}
	return true, nil
}

// object reads a JSON object field (details, currency) as stored bytes.
func (f fields) object(key string, current []byte) ([]byte, error) {
	var m map[string]any
	present, err := f.decode(key, &m, false)
	if err != nil || !present {
		return current, err
	}
	if m == nil {
		return nil, httpx.Unprocessable("%s must be an object", key)
	}
	return json.Marshal(m)
}

func checkLevel(field string, level int32) error {
	if level < 1 || level > 20 {
		return httpx.Unprocessable("%s must be 1 to 20", field)
	}
	return nil
}
