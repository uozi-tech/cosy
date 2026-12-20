package sls

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pierrec/lz4/v4"
)

const (
	maxResponseBytes = 64 << 20
	maxErrorBytes    = 4 << 10
)

// The names are put into the host and the path of a request, so nothing but
// what SLS allows in them is let through.
var (
	projectName  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	logstoreName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]*[a-z0-9])?$`)
)

// Client is an SLS HTTP API client for management and data operations.
type Client struct {
	endpoint   string
	creds      Credentials
	httpClient *http.Client
}

// NewClient creates a new SLS API client.
func NewClient(endpoint string, creds Credentials) *Client {
	endpoint = strings.TrimRight(endpoint, "/")
	return &Client{
		endpoint: endpoint,
		creds:    creds,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// baseURL returns the full scheme+host for a project.
func (c *Client) baseURL(project string) string {
	ep := c.endpoint
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		ep = "https://" + ep
	}
	// insert project as subdomain: https://project.cn-hangzhou.log.aliyuncs.com
	if project != "" {
		scheme, host := splitSchemeHost(ep)
		ep = scheme + project + "." + host
	}
	return ep
}

func splitSchemeHost(u string) (scheme, host string) {
	if idx := strings.Index(u, "://"); idx >= 0 {
		return u[:idx+3], u[idx+3:]
	}
	return "https://", u
}

// do executes a signed HTTP request and returns the response body.
// On non-200 status, an *Error is returned.
// An empty project sends the request to the endpoint itself.
func (c *Client) do(method, project, logstore, uri string, headers map[string]string, body []byte) ([]byte, error) {
	return c.doContext(context.Background(), method, project, logstore, uri, headers, body)
}

func (c *Client) doContext(ctx context.Context, method, project, logstore, uri string, headers map[string]string, body []byte) ([]byte, error) {
	if project != "" && !projectName.MatchString(project) {
		return nil, fmt.Errorf("sls: invalid project name %q", project)
	}
	if !logstoreName.MatchString(logstore) {
		return nil, fmt.Errorf("sls: invalid logstore name %q", logstore)
	}
	base := c.baseURL(project)

	if headers == nil {
		headers = make(map[string]string)
	}
	if _, ok := headers[headerBodyRawSize]; !ok {
		headers[headerBodyRawSize] = strconv.Itoa(len(body))
	}
	sign(method, uri, headers, body, c.creds)

	req, err := http.NewRequestWithContext(ctx, method, base+uri, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("sls: create request: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sls: http request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
		slsErr := &Error{}
		if json.Unmarshal(respBody, slsErr) != nil {
			slsErr.Code = "Unknown"
			slsErr.Message = string(respBody)
		}
		slsErr.HTTPCode = int32(resp.StatusCode)
		slsErr.RequestID = resp.Header.Get("x-log-requestid")
		return nil, slsErr
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("sls: read response: %w", err)
	}
	if len(respBody) > maxResponseBytes {
		return nil, fmt.Errorf("sls: response larger than %d bytes", maxResponseBytes)
	}
	return respBody, nil
}

// ---------- Management APIs ----------

// GetLogStore checks if a LogStore exists. Returns nil on success.
func (c *Client) GetLogStore(project, logstore string) error {
	h := map[string]string{"x-log-bodyrawsize": "0"}
	_, err := c.do("GET", project, logstore, "/logstores/"+logstore, h, nil)
	return err
}

// CreateLogStore creates a new LogStore.
func (c *Client) CreateLogStore(project, logstore string, ttl, shardCount int, autoSplit bool, maxSplitShard int) error {
	payload := struct {
		Name          string `json:"logstoreName"`
		TTL           int    `json:"ttl"`
		ShardCount    int    `json:"shardCount"`
		AutoSplit     bool   `json:"autoSplit"`
		MaxSplitShard int    `json:"maxSplitShard"`
	}{logstore, ttl, shardCount, autoSplit, maxSplitShard}
	body, _ := json.Marshal(payload)

	h := map[string]string{
		"x-log-bodyrawsize": strconv.Itoa(len(body)),
		"Content-Type":      "application/json",
	}
	_, err := c.do("POST", project, logstore, "/logstores", h, body)
	return err
}

// GetIndex retrieves the index configuration for a LogStore.
func (c *Client) GetIndex(project, logstore string) (*Index, error) {
	h := map[string]string{
		"x-log-bodyrawsize": "0",
		"Content-Type":      "application/json",
	}
	data, err := c.do("GET", project, logstore, fmt.Sprintf("/logstores/%s/index", logstore), h, nil)
	if err != nil {
		return nil, err
	}
	idx := &Index{}
	if err := json.Unmarshal(data, idx); err != nil {
		return nil, fmt.Errorf("sls: decode index: %w", err)
	}
	return idx, nil
}

// CreateIndex creates an index for a LogStore.
func (c *Client) CreateIndex(project, logstore string, index Index) error {
	body, _ := json.Marshal(index)
	h := map[string]string{
		"x-log-bodyrawsize": strconv.Itoa(len(body)),
		"Content-Type":      "application/json",
	}
	_, err := c.do("POST", project, logstore, fmt.Sprintf("/logstores/%s/index", logstore), h, body)
	return err
}

// UpdateIndex updates the index configuration for a LogStore.
func (c *Client) UpdateIndex(project, logstore string, index Index) error {
	body, _ := json.Marshal(index)
	h := map[string]string{
		"x-log-bodyrawsize": strconv.Itoa(len(body)),
		"Content-Type":      "application/json",
	}
	_, err := c.do("PUT", project, logstore, fmt.Sprintf("/logstores/%s/index", logstore), h, body)
	return err
}

// AddIndexKeys adds the field indexes of keys that the index of a LogStore does
// not have yet and returns their names. Everything else in the index is sent
// back as it was read, settings this package does not know included.
func (c *Client) AddIndexKeys(project, logstore string, keys map[string]IndexKey) ([]string, error) {
	uri := fmt.Sprintf("/logstores/%s/index", logstore)
	data, err := c.do("GET", project, logstore, uri, nil, nil)
	if err != nil {
		return nil, err
	}
	var index, current map[string]json.RawMessage
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("sls: decode index: %w", err)
	}
	if raw, ok := index["keys"]; ok {
		if err := json.Unmarshal(raw, &current); err != nil {
			return nil, fmt.Errorf("sls: decode index keys: %w", err)
		}
	}
	// Either can be missing or null.
	if index == nil {
		index = make(map[string]json.RawMessage)
	}
	if current == nil {
		current = make(map[string]json.RawMessage)
	}

	var added []string
	for name, key := range keys {
		if _, ok := current[name]; !ok {
			current[name], _ = json.Marshal(key)
			added = append(added, name)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	sort.Strings(added)
	index["keys"], _ = json.Marshal(current)
	// These are in the answer only, not parameters of UpdateIndex.
	for _, field := range []string{"index_mode", "lastModifyTime", "storage"} {
		delete(index, field)
	}
	body, err := json.Marshal(index)
	if err != nil {
		return nil, fmt.Errorf("sls: encode index: %w", err)
	}
	_, err = c.do("PUT", project, logstore, uri, map[string]string{"Content-Type": "application/json"}, body)
	if err != nil {
		return nil, err
	}
	return added, nil
}

// ---------- Data API ----------

// GetLogsRequest describes an indexed SLS log query.
type GetLogsRequest struct {
	From    int64  `json:"from"`
	To      int64  `json:"to"`
	Lines   int64  `json:"line"`
	Offset  int64  `json:"offset"`
	Reverse bool   `json:"reverse"`
	Query   string `json:"query"`
}

// GetLogs queries indexed logs using the SLS v3 API.
func (c *Client) GetLogs(ctx context.Context, project, logstore string, query GetLogsRequest) ([]map[string]string, error) {
	body, err := json.Marshal(query)
	if err != nil {
		return nil, fmt.Errorf("sls: encode logs query: %w", err)
	}
	headers := map[string]string{
		"Content-Type": "application/json",
	}
	data, err := c.doContext(ctx, http.MethodPost, project, logstore, "/logstores/"+logstore+"/logs", headers, body)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data []map[string]string `json:"data"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("sls: decode logs: %w", err)
	}
	return response.Data, nil
}

// PutLogs sends a LogGroup to SLS via load-balanced shards.
func (c *Client) PutLogs(project, logstore string, lg *LogGroup) error {
	return c.PutLogsContext(context.Background(), project, logstore, lg)
}

// PutLogsContext is PutLogs with a context that can end the request.
func (c *Client) PutLogsContext(ctx context.Context, project, logstore string, lg *LogGroup) error {
	raw := MarshalLogGroup(lg)
	if len(raw) == 0 {
		return nil
	}

	compressed, rawSize, err := compressLZ4(raw)
	if err != nil {
		return fmt.Errorf("sls: lz4 compress: %w", err)
	}

	h := map[string]string{
		"x-log-compresstype": "lz4",
		"x-log-bodyrawsize":  strconv.Itoa(rawSize),
		"Content-Type":       "application/x-protobuf",
	}
	_, err = c.doContext(ctx, http.MethodPost, project, logstore, fmt.Sprintf("/logstores/%s/shards/lb", logstore), h, compressed)
	return err
}

func compressLZ4(data []byte) (compressed []byte, rawSize int, err error) {
	rawSize = len(data)
	out := make([]byte, lz4.CompressBlockBound(rawSize))
	var ht [1 << 16]int
	n, err := lz4.CompressBlock(data, out, ht[:])
	if err != nil {
		return nil, rawSize, err
	}
	if n == 0 {
		// incompressible: wrap as lz4 literal-only block
		n = copyLiteralOnly(data, out)
	}
	return out[:n], rawSize, nil
}

// copyLiteralOnly encodes src as an lz4 literal-only block (no matches).
func copyLiteralOnly(src, dst []byte) int {
	lLen := len(src)
	di := 0
	if lLen < 0xF {
		dst[di] = byte(lLen << 4)
	} else {
		dst[di] = 0xF0
		di++
		remaining := lLen - 0xF
		for remaining >= 0xFF {
			dst[di] = 0xFF
			di++
			remaining -= 0xFF
		}
		dst[di] = byte(remaining)
	}
	di++
	di += copy(dst[di:], src)
	return di
}
