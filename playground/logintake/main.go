// Command logintake exercises the direct log writer end to end without a
// database or Redis: it reads [log_intake] from LOG_INTAKE_* (and an optional
// config file), writes run-log lines, serves audited requests to itself,
// then calls logger.Sync and prints the sender's counters to stdout.
//
//	LOG_INTAKE_URL=http://127.0.0.1:9000 LOG_INTAKE_TOKEN=... \
//	LOG_INTAKE_SERVICE=demo LOG_INTAKE_API_LOG_STORE_ID=... \
//	LOG_INTAKE_DEFAULT_LOG_STORE_ID=... go run ./playground/logintake
//
// It exits 1 when nothing was sent or a line was dropped.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/uozi-tech/cosy/logger"
	"github.com/uozi-tech/cosy/settings"
)

func main() {
	config := flag.String("config", "", "optional app.ini; LOG_INTAKE_* variables override it")
	requests := flag.Int("requests", 2, "audited requests to send to the built-in server")
	flag.Parse()

	if *config == "" {
		// settings.Init needs a path; a missing file is tolerated and the
		// environment fills the sections.
		*config = "logintake-example-does-not-exist.ini"
	}
	settings.Init(*config)
	if !settings.LogIntakeSettings.Enable() {
		fmt.Fprintln(os.Stderr, "set LOG_INTAKE_URL, LOG_INTAKE_TOKEN, LOG_INTAKE_SERVICE and LOG_INTAKE_API_LOG_STORE_ID and/or LOG_INTAKE_DEFAULT_LOG_STORE_ID")
		os.Exit(2)
	}
	gin.SetMode(gin.ReleaseMode)
	logger.Init(gin.DebugMode)

	logger.Debug("logintake example: debug line")
	logger.Info("logintake example: info line")
	logger.Warnf("logintake example: warn line %d", 3)
	logger.Error("logintake example: error line")

	router := gin.New()
	router.Use(logger.AuditMiddleware(func(c *gin.Context, logMap map[string]string) {
		logMap["example"] = "logintake"
	}))
	router.GET("/hello", func(c *gin.Context) {
		logger.NewSessionLogger(c).Info("handling /hello")
		c.JSON(http.StatusOK, gin.H{"hello": "world"})
	})
	router.POST("/echo", func(c *gin.Context) {
		body, _ := io.ReadAll(c.Request.Body)
		logger.NewSessionLogger(c).Infof("echoing %d bytes", len(body))
		c.Data(http.StatusOK, "application/json", body)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: router, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	base := "http://" + ln.Addr().String()

	client := &http.Client{Timeout: 10 * time.Second}
	for i := 0; i < *requests; i++ {
		var resp *http.Response
		if i%2 == 0 {
			resp, err = client.Get(fmt.Sprintf("%s/hello?i=%d", base, i))
		} else {
			resp, err = client.Post(base+"/echo", "application/json", strings.NewReader(fmt.Sprintf(`{"i":%d}`, i)))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "request:", err)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		fmt.Printf("request %d: %s\n", i, resp.Status)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = srv.Shutdown(ctx)
	cancel()

	logger.Sync()

	stats := logger.LogIntakeStats()
	out, _ := json.MarshalIndent(stats, "", "  ")
	fmt.Println(string(out))

	var sent, dropped int64
	for _, st := range stats {
		sent += st.SentLines
		dropped += st.Dropped()
	}
	if sent == 0 || dropped > 0 {
		os.Exit(1)
	}
}
