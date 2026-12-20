package logger

import (
	"encoding/json"
	"io"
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
		"any case":                {jsonType, `{"PASSWORD" : "leak", "ok":1}`, `{"PASSWORD" : "[REDACTED]", "ok":1}`},
		"part of a name":          {jsonType, `{"new_password_2":"leak"}`, `{"new_password_2":"[REDACTED]"}`},
		"escaped name":            {jsonType, `{"pass\u0077ord":"leak"}`, `{"pass\u0077ord":"[REDACTED]"}`},
		"escaped quote":           {jsonType, `{"token":"a\"leak","b":"c"}`, `{"token":"[REDACTED]","b":"c"}`},
		"number and null":         {jsonType, `{"token":123456,"secret":null}`, `{"token":"[REDACTED]","secret":"[REDACTED]"}`},
		"object and array":        {jsonType, `{"token":{"a":["]leak"]},"secrets":["leak",{"b":"}leak"}],"c":1}`, `{"token":"[REDACTED]","secrets":"[REDACTED]","c":1}`},
		"in an array":             {jsonType, `[{"token":"leak"},{"token":"leak"}]`, `[{"token":"[REDACTED]"},{"token":"[REDACTED]"}]`},
		"a +json type":            {"application/vnd.api+json; charset=utf-8", `{"token":"leak"}`, `{"token":"[REDACTED]"}`},
		"JSON without a type":     {"", `{"token":"leak"}`, `{"token":"[REDACTED]"}`},
		"JSON in a string":        {jsonType, `{"payload":"{\"password\":\"leak\",\"a\":1}"}`, `{"payload":"{\"password\":\"[REDACTED]\",\"a\":1}"}`},
		"JSON in text":            {jsonType, `{"log":"5\" got {\"password\": \"leak\", \"pwd\":1234} twice"}`, `{"log":"5\" got {\"password\": \"[REDACTED]\", \"pwd\":\"[REDACTED]\"} twice"}`},
		"URL in a string":         {jsonType, `{"url":"https://a.b/c?token=leak\u0026x=1"}`, `{"url":"https://a.b/c?token=%5BREDACTED%5D&x=1"}`},
		"empty pair at the end":   {jsonType, `{"url":"/c?token=","b":"c"}`, `{"url":"/c?token=%5BREDACTED%5D","b":"c"}`},
		"quoted attribute":        {jsonType, `{"xml":"<login user=\"bob\" password=\"le ak\" pwd = 'le ak'/>"}`, `{"xml":"<login user=\"bob\" password=\"[REDACTED]\" pwd = '[REDACTED]'/>"}`},
		"GraphQL":                 {jsonType, `{"query":"mutation { login(user: \"bob\", password: \"le\\\"ak\", id: 5) { token } }"}`, `{"query":"mutation { login(user: \"bob\", password: \"[REDACTED]\", id: 5) { token } }"}`},
		"GraphQL input":           {jsonType, `{"query":"{ a(in: {apiKey:\"leak\", b: \"c\"}, tokens: [\"leak\"], credentials: {pass: \"leak\"}, secret: \"\"\"le\"ak\"\"\") }"}`, `{"query":"{ a(in: {apiKey:\"[REDACTED]\", b: \"c\"}, tokens: \"[REDACTED]\", credentials: \"[REDACTED]\", secret: \"[REDACTED]\") }"}`},
		"text that opens a block": {jsonType, `{"q":"\"\"\" password=leak \"\"\""}`, `{"q":"\"\"\" password=%5BREDACTED%5D \"\"\""}`},
		"strings in a row":        {jsonType, `"""password=leak"""`, `"""password=%5BREDACTED%5D"""`},
		"SQL":                     {jsonType, `{"q":"SET password = 'it''s leak', a = '' WHERE b = 'c'"}`, `{"q":"SET password = '[REDACTED]', a = '' WHERE b = 'c'"}`},
		"prose":                   {jsonType, `{"message":"invalid token: signature expired"}`, `{"message":"invalid token: signature expired"}`},
		"value is no name":        {jsonType, `{"type":"password","a":"token"}`, `{"type":"password","a":"token"}`},
		"form":                    {form, `user=a+b&password=le ak;leak&x=1`, `user=a+b&password=%5BREDACTED%5D&x=1`},
		"form, encoded name":      {form, `pass%77ord=leak&user%5Btoken%5D=leak`, `pass%77ord=%5BREDACTED%5D&user%5Btoken%5D=%5BREDACTED%5D`},
		"form, URL in value":      {form, `next=https%3A%2F%2Fa%2F%3Ftoken%3Dleak%26b%3D1&x=%41`, `next=https%3A%2F%2Fa%2F%3Ftoken%3D%255BREDACTED%255D%26b%3D1&x=%41`},
		"form, JSON in value":     {form, `data=%7B%22token%22%3A%22leak%22%7D`, `data=%7B%22token%22%3A%22%5BREDACTED%5D%22%7D`},
		"form, broken escape":     {form, `data=%7B%22token%22%3A%22leak%22%7D%`, `data=%7B%22token%22%3A%22%5BREDACTED%5D%22%7D%25`},
		"JSON sent as a form":     {form, `{"password":"leak","b":"a=1"}`, `{"password":"[REDACTED]","b":"a=1"}`},
		"cut value":               {jsonType, `{"a":"` + filler[:65000] + `","password":"leak` + filler, `{"a":"` + filler[:65000] + `","password":"[REDACTED]" [truncated]`},
		"cut object":              {jsonType, `{"a":"` + filler[:65000] + `","secret":{"b":"leak` + filler, `{"a":"` + filler[:65000] + `","secret":"[REDACTED]" [truncated]`},
		"XML":                     {"application/xml", `<a><password>leak</password></a>`, `[body skipped: application/xml, 32 bytes]`},
		"raw GraphQL":             {"application/graphql", `{ a(password: "leak") }`, `[body skipped: application/graphql, 23 bytes]`},
		"plain text":              {"text/plain; charset=utf-8", `password: leak`, `[body skipped: text/plain, 14 bytes]`},
		"YAML":                    {"text/yaml", `password: leak`, `[body skipped: text/yaml, 14 bytes]`},
		"events":                  {"text/event-stream", "data: {}\n\n", `[body skipped: text/event-stream, 10 bytes]`},
		"multipart, no type":      {"", "--b\r\nContent-Disposition: form-data; name=\"password\"\r\n\r\nleak\r\n--b--", `[body skipped: no Content-Type, 67 bytes]`},
		"form without a type":     {"", `user=a&password=leak`, `[body skipped: no Content-Type, 20 bytes]`},
		"YAML that claims JSON":   {jsonType, `password: leak`, `[body skipped: malformed application/json, 14 bytes]`},
		"loose JSON":              {jsonType, `{password: leak}`, `[body skipped: malformed application/json, 16 bytes]`},
		"YAML that claims form":   {form, "password: leak\nb: a=1", `[body skipped: malformed application/x-www-form-urlencoded, 21 bytes]`},
		"large, of another type":  {"image/png", filler + "x", `[body skipped: image/png, 65537 bytes]`},
		"empty":                   {"image/png", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(c.body))
			if c.contentType != "" {
				req.Header.Set("Content-Type", c.contentType)
			}
			_, record := auditOf(t, keepRecord, req, func(c *gin.Context) {
				body, _ := io.ReadAll(c.Request.Body)
				if contentType := c.GetHeader("Content-Type"); contentType != "" {
					c.Header("Content-Type", contentType)
				}
				_, _ = c.Writer.Write(body)
			})
			for _, field := range []string{"req_body", "resp_body"} {
				if record[field] != c.want {
					t.Errorf("%s\n got %.300s … %s\nwant %.300s", field, record[field], tail(record[field]), c.want)
				}
			}
		})
	}
}

// What only a header can carry: a quoted value, cut or not.
func TestAuditMasksParametersOfAHeader(t *testing.T) {
	m := newAuditMask(DefaultAuditMaskRules())
	for value, want := range map[string]string{
		`Digest user="bob", password="le ak"`:      `Digest user="bob", password="[REDACTED]"`,
		`a='1', password='le ak', b=2`:             `a='1', password='[REDACTED]', b=2`,
		`password="le\"ak"; b="c"`:                 `password="[REDACTED]"; b="c"`,
		`password="leak`:                           `password="[REDACTED]"`,
		`{\"password\":\"leak\",\"b\":\"c\"}`:      `{\"password\":\"[REDACTED]\",\"b\":\"c\"}`,
		`/a?token=leak&b=1`:                        `/a?token=%5BREDACTED%5D&b=1`,
		`{"token":"leak"}`:                         `{"token":"[REDACTED]"}`,
		`https://a.b:80/c?d=e`:                     `https://a.b:80/c?d=e`,
		`for=192.0.2.1;proto=http;host="a:80"`:     `for=192.0.2.1;proto=http;host="a:80"`,
		`Mozilla/5.0 (X11; rv:1.0) Gecko/2010 a:b`: `Mozilla/5.0 (X11; rv:1.0) Gecko/2010 a:b`,
	} {
		got := decodeHeader(t, m.header(http.Header{"X-Value": {value}})).Get("X-Value")
		if got != want {
			t.Errorf("%s\n got %s\nwant %s", value, got, want)
		}
	}
}

func TestDefaultAuditMaskRules(t *testing.T) {
	m := newAuditMask(DefaultAuditMaskRules())
	header := http.Header{}
	hidden := []string{
		"Authorization", "Proxy-Authorization", "X-Forwarded-Authorization", "Cookie", "Set-Cookie",
		"Sec-Websocket-Protocol", "X-Api-Key", "Apikey", "X-Auth-Token", "X-Jwt-Assertion",
	}
	shown := []string{"Content-Type", "X-Request-Id", "X-Signature", "Sec-Websocket-Key", "Accept"}
	for _, name := range append(hidden, shown...) {
		header.Set(name, "value")
	}
	masked := decodeHeader(t, m.header(header))
	for _, name := range hidden {
		if masked.Get(name) != maskedValue {
			t.Errorf("header %s is shown", name)
		}
	}
	for _, name := range shown {
		if masked.Get(name) != "value" {
			t.Errorf("header %s is hidden", name)
		}
	}
	for _, name := range []string{"password", "userPassword", "passwd", "db_pwd", "access_token", "clientSecret", "api_key", "apiKey",
		"API-KEY", "authorization", "credential", "aws_credentials", "private_key", "privateKey", "jwt", "id_jwt"} {
		if !m.hides(name) {
			t.Errorf("%s is shown", name)
		}
	}
	for _, name := range []string{"code", "sig", "signature", "key", "public_key", "author", "name", "state"} {
		if m.hides(name) {
			t.Errorf("%s is hidden", name)
		}
	}
}

func TestAuditMasksACutStringOfJSON(t *testing.T) {
	inner := `{"a":"` + strings.Repeat("x", 65000) + `","password":"leak` + strings.Repeat("y", 1000)
	outer, _ := json.Marshal(inner)
	for cut := range 40 {
		// Every way to cut the escapes around the field.
		body := string(outer[:65020+cut])
		req := httptest.NewRequest(http.MethodPost, "/route/1", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		_, record := auditOf(t, keepRecord, req, echo)
		if strings.Contains(record["req_body"], "leak") {
			t.Fatalf("cut at %d: %s", cut, tail(record["req_body"]))
		}
	}
}

func tail(s string) string { return s[max(0, len(s)-80):] }
