package wallet

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func call(t *testing.T, h http.Handler, method, path, body, key string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: response is not JSON: %s", method, path, w.Body)
	}
	return w.Code, out
}

func TestHTTPFlow(t *testing.T) {
	h := NewHandler(NewMemoryStore())

	_, a := call(t, h, "POST", "/accounts", "", "")
	_, b := call(t, h, "POST", "/accounts", "", "")
	idA, idB := a["id"].(string), b["id"].(string)

	// The same deposit sent twice counts once.
	for range 2 {
		if code, out := call(t, h, "POST", "/accounts/"+idA+"/deposits", `{"amount_paise": 500}`, "k1"); code != 201 {
			t.Fatalf("deposit: %d %v", code, out)
		}
	}
	transfer := `{"from_account_id":"` + idA + `","to_account_id":"` + idB + `","amount_paise":`
	if code, out := call(t, h, "POST", "/transfers", transfer+`200}`, ""); code != 201 {
		t.Fatalf("transfer: %d %v", code, out)
	}
	if code, out := call(t, h, "POST", "/transfers", transfer+`301}`, ""); code != 422 {
		t.Fatalf("transfer over the balance: %d %v", code, out)
	}

	_, a = call(t, h, "GET", "/accounts/"+idA, "", "")
	_, b = call(t, h, "GET", "/accounts/"+idB, "", "")
	if a["balance_paise"] != 300.0 || b["balance_paise"] != 200.0 {
		t.Errorf("balances are %v and %v, want 300 and 200", a["balance_paise"], b["balance_paise"])
	}
}

func TestHTTPBadRequests(t *testing.T) {
	h := NewHandler(NewMemoryStore())
	_, a := call(t, h, "POST", "/accounts", "", "")
	id := a["id"].(string)
	deposits := "/accounts/" + id + "/deposits"

	for name, tc := range map[string]struct {
		method, path, body string
		want               int
	}{
		"fractional paise":   {"POST", deposits, `{"amount_paise": 10.5}`, 400},
		"amount as a string": {"POST", deposits, `{"amount_paise": "10"}`, 400},
		"missing amount":     {"POST", deposits, `{}`, 400},
		"unknown field":      {"POST", deposits, `{"amount": 10}`, 400},
		"not JSON":           {"POST", deposits, `hello`, 400},
		"two objects":        {"POST", deposits, `{"amount_paise": 1}{}`, 400},
		"no sender":          {"POST", "/transfers", `{"to_account_id":"` + id + `","amount_paise":10}`, 400},
		"unknown account":    {"GET", "/accounts/nope", "", 404},
	} {
		t.Run(name, func(t *testing.T) {
			if code, out := call(t, h, tc.method, tc.path, tc.body, ""); code != tc.want {
				t.Errorf("got %d %v, want %d", code, out, tc.want)
			}
		})
	}
	if _, a = call(t, h, "GET", "/accounts/"+id, "", ""); a["balance_paise"] != 0.0 {
		t.Errorf("a refused request changed the balance to %v", a["balance_paise"])
	}
}
