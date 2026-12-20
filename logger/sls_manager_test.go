package logger

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/uozi-tech/cosy/sls"
)

func TestCorrelationIndexes(t *testing.T) {
	manager := &SLSManager{}

	apiIndex := manager.createAPILogStoreIndex()
	if key, ok := apiIndex.Keys[FieldCorrelationID]; !ok || key.Type != "text" {
		t.Fatalf("expected API Log correlation index, got %#v", key)
	}

	defaultIndex := manager.createDefaultLogStoreIndex()
	for _, field := range []string{FieldCorrelationID, FieldRequestID, FieldLogType, FieldDBCaller} {
		if key, ok := defaultIndex.Keys[field]; !ok || key.Type != "text" {
			t.Errorf("expected Default Log index for %s, got %#v", field, key)
		}
	}
}

// indexStore answers GetIndex with index and records what is written to it.
func indexStore(t *testing.T, index string) (manager *SLSManager, written func() []map[string]any) {
	t.Helper()
	var updates []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if index == "" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errorCode":"IndexConfigNotExist","errorMessage":"index config doesn't exist"}`))
				return
			}
			_, _ = w.Write([]byte(index))
			return
		}
		body, _ := io.ReadAll(r.Body)
		var update map[string]any
		if err := json.Unmarshal(body, &update); err != nil {
			t.Error(err)
		}
		update["method"] = r.Method
		updates = append(updates, update)
		index = string(body)
	}))
	t.Cleanup(srv.Close)
	return &SLSManager{client: sls.NewClient(srv.URL, sls.Credentials{})}, func() []map[string]any { return updates }
}

func TestEnsureIndexOnlyAddsWhatIsMissing(t *testing.T) {
	manager, written := indexStore(t, `{
		"index_mode": "v2", "lastModifyTime": 1524155379, "storage": "pg",
		"ttl": 30, "max_text_len": 16384, "log_reduce": true,
		"line": {"token": ["|"], "caseSensitive": true, "chn": true},
		"keys": {
			"tenant": {"type": "json", "doc_value": true, "alias": "t", "json_keys": {"id": {"type": "long"}}},
			"level": {"type": "text", "token": [","], "caseSensitive": true, "doc_value": true}
		}
	}`)
	if err := manager.EnsureLogStoreIndex("", "app"); err != nil {
		t.Fatal(err)
	}
	updates := written()
	if len(updates) != 1 || updates[0]["method"] != http.MethodPut {
		t.Fatalf("%v", updates)
	}
	got := updates[0]
	keys := got["keys"].(map[string]any)
	for field := range manager.createDefaultLogStoreIndex().Keys {
		if keys[field] == nil {
			t.Errorf("index for %s not added", field)
		}
	}
	custom, _ := json.Marshal([]any{keys["tenant"], keys["level"], got["line"], got["ttl"], got["max_text_len"], got["log_reduce"]})
	want := `[{"alias":"t","doc_value":true,"json_keys":{"id":{"type":"long"}},"type":"json"},` +
		`{"caseSensitive":true,"doc_value":true,"token":[","],"type":"text"},` +
		`{"caseSensitive":true,"chn":true,"token":["|"]},30,16384,true]`
	if string(custom) != want {
		t.Errorf("the project's own settings changed:\n got %s\nwant %s", custom, want)
	}
	for _, field := range []string{"index_mode", "lastModifyTime", "storage"} {
		if _, sent := got[field]; sent {
			t.Errorf("%s is not a parameter of UpdateIndex", field)
		}
	}

	if err := manager.EnsureLogStoreIndex("", "app"); err != nil {
		t.Fatal(err)
	}
	if n := len(written()); n != 1 {
		t.Errorf("a complete index was written again: %d updates", n)
	}
}

func TestEnsureIndexCreatesAnAbsentOne(t *testing.T) {
	manager, written := indexStore(t, "")
	if err := manager.EnsureLogStoreIndex("", "app"); err != nil {
		t.Fatal(err)
	}
	if updates := written(); len(updates) != 1 || updates[0]["method"] != http.MethodPost || updates[0]["line"] == nil {
		t.Fatalf("%v", updates)
	}
}

func TestEnsureIndexAddsFieldsToAFullTextIndex(t *testing.T) {
	for _, index := range []string{`{"line":{"token":["|"]}}`, `{"line":{"token":["|"]},"keys":null}`} {
		manager, written := indexStore(t, index)
		if err := manager.EnsureLogStoreIndex("", "app"); err != nil {
			t.Fatal(err)
		}
		if updates := written(); len(updates) != 1 || updates[0]["keys"].(map[string]any)["level"] == nil {
			t.Fatalf("%s: %v", index, updates)
		}
	}
}
