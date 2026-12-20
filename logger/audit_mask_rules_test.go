package logger

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func setMaskRules(t *testing.T, rules AuditMaskRules) {
	t.Helper()
	settleAudits(t)
	SetAuditMaskRules(rules)
	t.Cleanup(func() { settleAudits(t); SetAuditMaskRules(DefaultAuditMaskRules()) })
}

func maskProbe() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/route/1?id_number=a&token=b", strings.NewReader(
		`{"id_number":"a","token":"b","max_tokens":4096}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "c")
	req.Header.Set("X-Session", "d")
	return req
}

func TestAuditMaskRulesCanBeExtended(t *testing.T) {
	rules := DefaultAuditMaskRules()
	rules.Headers = append(rules.Headers, "X-Session")
	rules.Contains = append(rules.Contains, "ID_Number", "")
	rules.Exclude = append(rules.Exclude, "Max_Tokens")
	setMaskRules(t, rules)
	_, record := auditOf(t, nil, maskProbe(), echo)
	if record["req_url"] != "/route/1?id_number=%5BREDACTED%5D&token=%5BREDACTED%5D" {
		t.Error(record["req_url"])
	}
	if want := `{"id_number":"[REDACTED]","token":"[REDACTED]","max_tokens":4096}`; record["req_body"] != want || record["resp_body"] != want {
		t.Error(record["req_body"], record["resp_body"])
	}
	if h := decodeHeader(t, record["req_header"]); h.Get("X-Session") != "[REDACTED]" || h.Get("Authorization") != "[REDACTED]" || h.Get("Content-Type") != "application/json" {
		t.Error(h)
	}
	if d := DefaultAuditMaskRules(); len(d.Contains) != 3 || len(d.Exclude) != 0 {
		t.Errorf("extending changed the defaults: %+v", d)
	}
}

func TestAuditMaskRulesCanBeReplaced(t *testing.T) {
	setMaskRules(t, AuditMaskRules{})
	_, record := auditOf(t, nil, maskProbe(), echo)
	if strings.Contains(record["req_url"]+record["req_body"]+record["resp_body"]+record["req_header"], "REDACTED") {
		t.Errorf("empty rules still mask: %v", record)
	}
}

func TestAuditBodiesCanBeTurnedOffForARoute(t *testing.T) {
	_, record := auditOf(t, nil, maskProbe(), SkipAuditBodyMiddleware(), echo)
	const want = "[body skipped: turned off for this route]"
	if record["req_body"] != want || record["resp_body"] != want {
		t.Errorf("request %q, response %q", record["req_body"], record["resp_body"])
	}
	if record["resp_status_code"] != "200" || record["req_url"] == "" {
		t.Errorf("the rest of the record is gone: %v", record)
	}
}

// A project's own redaction parses the fields and replaces what it knows.
func TestAuditRunsTheRedactionOfTheProjectOnMaskedData(t *testing.T) {
	redactJSON := func(raw string, hide func(map[string]any)) string {
		var fields map[string]any
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Errorf("not JSON after masking: %v: %s", err, raw)
		}
		hide(fields)
		out, _ := json.Marshal(fields)
		return string(out)
	}
	_, record := auditOf(t, func(_ *gin.Context, logMap map[string]string) {
		u, err := url.Parse(logMap["req_url"])
		if err != nil {
			t.Error(err)
			return
		}
		query := u.Query()
		query.Set("token", "***")
		query.Set("id_number", "***")
		u.RawQuery = query.Encode()
		logMap["req_url"] = u.String()
		logMap["req_header"] = redactJSON(logMap["req_header"], func(h map[string]any) { h["Authorization"] = []string{"***"} })
		logMap["req_body"] = redactJSON(logMap["req_body"], func(b map[string]any) { b["token"], b["id_number"] = "***", "***" })
	}, maskProbe(), echo)
	if record["req_url"] != "/route/1?id_number=%2A%2A%2A&token=%2A%2A%2A" {
		t.Error(record["req_url"])
	}
	if record["req_body"] != `{"id_number":"***","max_tokens":"[REDACTED]","token":"***"}` {
		t.Error(record["req_body"])
	}
}

func TestMaskingTwiceChangesNothing(t *testing.T) {
	m := currentAuditMask.Load()
	for _, s := range []string{
		`{"a":"{\"token\":\"x\"}","secret":[1,2],"u":"https://a/?token=1&b=2"}`,
		`a=1&token=x&next=https%3A%2F%2Fa%2F%3Ftoken%3Dleak`,
		`{"token":"cut`, `{"a":"{\"token\":\"cut`, `"`, `"\`, `=`, `token=`, `{"token":`, `%`, ``,
	} {
		for _, contentType := range []string{"application/json", "application/x-www-form-urlencoded"} {
			once := m.body(s, contentType)
			if twice := m.body(once, contentType); twice != once {
				t.Errorf("%s: %q, then %q", contentType, once, twice)
			}
		}
	}
}

// What a client sends must not be able to keep the audit busy.
func TestMaskingTakesLinearTime(t *testing.T) {
	m := currentAuditMask.Load()
	const size = maxAuditBodyBufferSize
	for name, s := range map[string]string{
		"pairs":                strings.Repeat("a=", size/2),
		"pairs, encoded":       strings.Repeat("a=%41", size/5),
		"percent signs":        "a=%" + strings.Repeat("25", size/2),
		"empty pairs":          strings.Repeat("&=", size/2),
		"quotes":               strings.Repeat(`"`, size),
		"escaped quotes":       `"` + strings.Repeat(`\"`, size/2),
		"escaped quotes, line": `"` + strings.Repeat(`\"`, size/2) + "\n",
		"escaped quotes, text": `"` + strings.Repeat(`\"`, size/2) + `"x`,
		"escaped lines":        `"` + strings.Repeat("\\\"\n", size/3) + `"x`,
		"backslashes":          `"` + strings.Repeat(`\`, size),
		"strings and spaces":   strings.Repeat(`"a"`+strings.Repeat(" ", 250), size/253),
		"keys":                 strings.Repeat(`"a":`, size/4),
		"open values":          strings.Repeat(`"token":[`, size/9),
		"brackets":             `"token":` + strings.Repeat(`[`, size),
		"unicode escapes":      `"` + strings.Repeat(`\u005c`, size/6) + `"`,
	} {
		for _, contentType := range []string{"application/json", "application/x-www-form-urlencoded"} {
			start := time.Now()
			m.body(s, contentType)
			if d := time.Since(start); d > time.Second {
				t.Errorf("%s as %s: %s", name, contentType, d)
			} else {
				t.Logf("%s as %s: %s", name, contentType, d)
			}
		}
	}
}

func FuzzMaskKeepsJSONAndHidesTheValue(f *testing.F) {
	f.Add("a", "b", `{"x":[1,"y=z"]}`)
	f.Add(`q"\`, "\n", "null")
	f.Fuzz(func(t *testing.T, key, value, other string) {
		var parsed any
		if json.Unmarshal([]byte(other), &parsed) != nil {
			parsed = other
		}
		doc := map[string]any{"token" + key: "s3cret-" + value, "o": parsed}
		raw, _ := json.Marshal(doc)
		nested, _ := json.Marshal(map[string]any{"n": string(raw)})
		for _, s := range []string{string(raw), string(nested)} {
			masked := currentAuditMask.Load().body(s, "application/json")
			if !json.Valid([]byte(masked)) {
				t.Fatalf("%s became %s", s, masked)
			}
			if strings.Contains(masked, "s3cret-") && !strings.Contains(key+value+other, "s3cret-") {
				t.Fatalf("%s became %s", s, masked)
			}
		}
	})
}
