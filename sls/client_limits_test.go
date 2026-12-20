package sls

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// endless answers with a body that never ends.
func endless(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		chunk := []byte(strings.Repeat(" ", 1<<20))
		for range 512 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}
}

type countingTransport struct{ read atomic.Int64 }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		resp.Body = &countingBody{resp.Body, &c.read}
	}
	return resp, err
}

type countingBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n.Add(int64(n))
	return n, err
}

func TestClientBoundsTheResponseBody(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		srv := httptest.NewServer(endless(status))
		transport := &countingTransport{}
		client := NewClient(srv.URL, Credentials{})
		client.httpClient = &http.Client{Transport: transport}
		_, err := client.GetLogs(context.Background(), "", "default", GetLogsRequest{})
		srv.Close()
		if err == nil {
			t.Errorf("status %d: an endless body was accepted", status)
		} else if len(err.Error()) > 8<<10 {
			t.Errorf("status %d: the error carries %d bytes of the body", status, len(err.Error()))
		}
		if n := transport.read.Load(); n > 65<<20 {
			t.Errorf("status %d: read %d bytes", status, n)
		}
	}
}

// The status decides about a retry, so the body must not change it.
func TestClientErrorKeepsTheHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"httpCode":200,"errorCode":"ServerBusy","errorMessage":"busy"}`))
	}))
	defer srv.Close()
	err := NewClient(srv.URL, Credentials{}).GetLogStore("", "store")
	var slsErr *Error
	if !errors.As(err, &slsErr) || slsErr.HTTPCode != http.StatusServiceUnavailable || slsErr.Code != "ServerBusy" || !isServerError(err) {
		t.Errorf("%v", err)
	}
}

func TestClientRefusesNamesThatAreNotSLSNames(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	client := NewClient(srv.URL, Credentials{})

	for _, project := range []string{"evil.example.com/", "a@b", "a#", "A-Project", "a b", "-ab", "pro_ject"} {
		if err := client.GetLogStore(project, "default"); err == nil || !strings.Contains(err.Error(), "project") {
			t.Errorf("project %q: %v", project, err)
		}
	}
	for _, store := range []string{"", "../other", "a/index", "a?x=1", "a b", "Store", "a%2fb", "_ab"} {
		calls := map[string]func() error{
			"GetLogStore":    func() error { return client.GetLogStore("", store) },
			"CreateLogStore": func() error { return client.CreateLogStore("", store, 1, 1, false, 1) },
			"GetIndex":       func() error { _, err := client.GetIndex("", store); return err },
			"CreateIndex":    func() error { return client.CreateIndex("", store, Index{}) },
			"UpdateIndex":    func() error { return client.UpdateIndex("", store, Index{}) },
			"PutLogs":        func() error { return client.PutLogs("", store, &LogGroup{Logs: []*Log{oneLog("x")}}) },
			"GetLogs": func() error {
				_, err := client.GetLogs(context.Background(), "", store, GetLogsRequest{})
				return err
			},
		}
		for name, call := range calls {
			if err := call(); err == nil || !strings.Contains(err.Error(), "logstore") {
				t.Errorf("%s with store %q: %v", name, store, err)
			}
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
	for _, store := range []string{"ab", "api-default", "api_default1"} {
		if err := client.GetLogStore("", store); err != nil {
			t.Errorf("store %q: %v", store, err)
		}
	}
}
