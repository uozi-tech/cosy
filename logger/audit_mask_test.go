package logger

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAuditMasksCredentialsForEveryDestination(t *testing.T) {
	rc, srv := captureRemotes(t)
	configureRemotes(t, srv, true, true)
	registered := &recordingDestination{}
	RegisterDestination(KindAudit, registered)

	req := httptest.NewRequest(http.MethodPost, "/route/1?page=2&access_token=leak-query", strings.NewReader(
		`{"user":"jacky","Password":"leak-body","nested":[{"clientSecret":{"a":"leak-nested"}}],"n":12345678901234567890}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer leak-auth")
	req.Header.Set("Cookie", "sid=leak-cookie")
	req.Header.Set("X-Monitor-Token", "leak-header")
	req.Header.Set("Referer", "https://app.example.com/reset?token=leak-referer&lang=en")
	req.Header.Set("Accept", "application/json")

	var seen map[string]string
	var original string
	_, monitor := auditOf(t, func(c *gin.Context, logMap map[string]string) {
		seen = map[string]string{}
		for k, v := range logMap {
			seen[k] = v
		}
		original = c.GetHeader("Authorization")
		logMap["user_id"] = "7"
	}, req, func(c *gin.Context) {
		_, _ = c.GetRawData()
		c.SetCookie("sid", "leak-set-cookie", 1, "", "", false, true)
		c.Header("Location", "/callback?token=leak-location")
		c.JSON(http.StatusOK, gin.H{"refresh_token": "leak-response", "ok": true})
	})
	Sync()

	if original != "Bearer leak-auth" {
		t.Errorf("the handler lost the request's own headers: %q", original)
	}
	records := map[string]map[string]string{"handler": seen, "monitor": monitor, "registered": {}}
	for _, f := range registered.lines[0] {
		records["registered"][f[0]] = f[1]
	}
	records["SLS"] = slsByStore(rc.slsRecords(), "sls-api")[0].fields
	_, lines := intakeLines(rc.intakeBatches(), "intake-api")
	records["intake"] = lines[0]

	for destination, record := range records {
		raw, _ := json.Marshal(record)
		if strings.Contains(string(raw), "leak-") {
			t.Errorf("%s received a credential: %s", destination, raw)
		}
		if want := `{"user":"jacky","Password":"[REDACTED]","nested":[{"clientSecret":"[REDACTED]"}],"n":12345678901234567890}`; record["req_body"] != want {
			t.Errorf("%s: request body %s", destination, record["req_body"])
		}
		if want := "/route/1?page=2&access_token=%5BREDACTED%5D"; record["req_url"] != want {
			t.Errorf("%s: URL %s", destination, record["req_url"])
		}
		header := decodeHeader(t, record["req_header"])
		if header.Get("Authorization") != "[REDACTED]" || header.Get("Accept") != "application/json" ||
			header.Get("Referer") != "https://app.example.com/reset?token=%5BREDACTED%5D&lang=en" {
			t.Errorf("%s: request header %v", destination, header)
		}
		if destination != "handler" && record["user_id"] != "7" {
			t.Errorf("%s: what the handler added is missing", destination)
		}
	}
}

func TestAuditMasksBodies(t *testing.T) {
	const (
		jsonType = "application/json"
		form     = "application/x-www-form-urlencoded"
	)
	filler := strings.Repeat("x", maxAuditBodyBufferSize)
	for name, c := range map[string]struct {
		contentType, body, want string
	}{
		"any case":            {jsonType, `{"PASSWORD" : "leak", "ok":1}`, `{"PASSWORD" : "[REDACTED]", "ok":1}`},
		"part of a name":      {jsonType, `{"new_password_2":"leak"}`, `{"new_password_2":"[REDACTED]"}`},
		"escaped name":        {jsonType, `{"pass\u0077ord":"leak"}`, `{"pass\u0077ord":"[REDACTED]"}`},
		"escaped quote":       {jsonType, `{"token":"a\"leak","b":"c"}`, `{"token":"[REDACTED]","b":"c"}`},
		"number and null":     {jsonType, `{"token":123456,"secret":null}`, `{"token":"[REDACTED]","secret":"[REDACTED]"}`},
		"object and array":    {jsonType, `{"token":{"a":["]leak"]},"secrets":["leak",{"b":"}leak"}],"c":1}`, `{"token":"[REDACTED]","secrets":"[REDACTED]","c":1}`},
		"in an array":         {jsonType, `[{"token":"leak"},{"token":"leak"}]`, `[{"token":"[REDACTED]"},{"token":"[REDACTED]"}]`},
		"JSON in a string":    {jsonType, `{"payload":"{\"password\":\"leak\",\"a\":1}"}`, `{"payload":"{\"password\":\"[REDACTED]\",\"a\":1}"}`},
		"URL in a string":     {jsonType, `{"url":"https://a.b/c?token=leak\u0026x=1"}`, `{"url":"https://a.b/c?token=%5BREDACTED%5D&x=1"}`},
		"value is no name":    {jsonType, `{"type":"password","a":"token"}`, `{"type":"password","a":"token"}`},
		"lines of JSON":       {"text/event-stream", "data: {\"token\":\"leak\"}\n\ndata: {\"token\":\"leak\"}\n", "data: {\"token\":\"[REDACTED]\"}\n\ndata: {\"token\":\"[REDACTED]\"}\n"},
		"after a stray quote": {"text/plain", `5" screen {"token":"leak"}`, `5" screen {"token":"[REDACTED]"}`},
		"form":                {form, `user=a+b&password=le ak;leak&x=1`, `user=a+b&password=%5BREDACTED%5D&x=1`},
		"form, encoded name":  {form, `pass%77ord=leak&user%5Btoken%5D=leak`, `pass%77ord=%5BREDACTED%5D&user%5Btoken%5D=%5BREDACTED%5D`},
		"form, URL in value":  {form, `next=https%3A%2F%2Fa%2F%3Ftoken%3Dleak%26b%3D1&x=%41`, `next=https%3A%2F%2Fa%2F%3Ftoken%3D%255BREDACTED%255D%26b%3D1&x=%41`},
		"form, JSON in value": {form, `data=%7B%22token%22%3A%22leak%22%7D`, `data=%7B%22token%22%3A%22%5BREDACTED%5D%22%7D`},
		"JSON sent as a form": {form, `{"password":"leak","b":"a=1"}`, `{"password":"[REDACTED]","b":"a=1"}`},
		"form without a type": {"", `user=a&password=leak`, `user=a&password=%5BREDACTED%5D`},
		"cut value":           {jsonType, `{"a":"` + filler[:65000] + `","password":"leak` + filler, `{"a":"` + filler[:65000] + `","password":"[REDACTED]" [truncated]`},
		"cut object":          {jsonType, `{"a":"` + filler[:65000] + `","secret":{"b":"leak` + filler, `{"a":"` + filler[:65000] + `","secret":"[REDACTED]" [truncated]`},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(c.body))
			if c.contentType != "" {
				req.Header.Set("Content-Type", c.contentType)
			}
			req.Header.Set("X-Original", c.contentType)
			_, record := auditOf(t, keepRecord, req, echo)
			if record["req_body"] != c.want {
				t.Errorf("\n got %.200s … %s\nwant %.200s", record["req_body"], tail(record["req_body"]), c.want)
			}
			if strings.Contains(record["resp_body"], "leak") && c.contentType != form {
				t.Errorf("response %s", tail(record["resp_body"]))
			}
		})
	}
}

func TestAuditMasksACutStringOfJSON(t *testing.T) {
	inner := `{"a":"` + strings.Repeat("x", 65000) + `","password":"leak` + strings.Repeat("y", 1000)
	outer, _ := json.Marshal(inner)
	for cut := range 40 {
		// Every way to cut the escapes around the field.
		body := string(outer[:65020+cut])
		_, record := auditOf(t, keepRecord, httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(body)), echo)
		if strings.Contains(record["req_body"], "leak") {
			t.Fatalf("cut at %d: %s", cut, tail(record["req_body"]))
		}
	}
}

func tail(s string) string { return s[max(0, len(s)-80):] }
