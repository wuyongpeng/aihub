// Command bench 并发调用网关的三种流式协议，打印客户端观察到的 TTFT 与总耗时分位。
// 请求带上 X-Mock-* 头，让 mock 上游的延迟固定，方便比较网关本身的开销。
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

func main() {
	base := flag.String("url", "http://127.0.0.1:8080", "gateway base url")
	envPath := flag.String("env", "dev/demo.env", "file with USER_KEY and ADMIN_KEY")
	n := flag.Int("n", 40, "requests per protocol")
	c := flag.Int("c", 8, "concurrency per protocol")
	flag.Parse()
	env, err := readEnv(*envPath)
	if err != nil {
		fatal(err)
	}
	if env["USER_KEY"] == "" || env["ADMIN_KEY"] == "" {
		fatal(fmt.Errorf("%s must contain USER_KEY and ADMIN_KEY (run make seed)", *envPath))
	}
	jobs := []job{
		{name: "chat", method: http.MethodPost, path: "/v1/chat/completions", key: env["USER_KEY"], auth: "bearer",
			body: `{"model":"eva-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "responses", method: http.MethodPost, path: "/v1/responses", key: env["USER_KEY"], auth: "bearer",
			body: `{"model":"eva-pro","stream":true,"input":"hi"}`},
		{name: "messages", method: http.MethodPost, path: "/v1/messages", key: env["ADMIN_KEY"], auth: "x-api-key",
			body: `{"model":"mega-sonnet","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
	}
	client := &http.Client{Transport: &http.Transport{
		MaxIdleConns:        *c * 3,
		MaxIdleConnsPerHost: *c * 3,
		IdleConnTimeout:     30 * time.Second,
	}}
	fmt.Printf("target %s  n=%d  concurrency=%d\n\n", *base, *n, *c)
	fmt.Println("| 协议 | 成功 | 失败 | TTFT P50 | TTFT P95 | TTFT P99 | 总耗时 P50 | 总耗时 P95 | 总耗时 P99 |")
	fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, j := range jobs {
		warm(client, *base, j)
		rep := run(client, *base, j, *n, *c)
		fmt.Printf("| %s | %d | %d | %s | %s | %s | %s | %s | %s |\n",
			j.name, rep.ok, rep.fail,
			ms(pct(rep.ttft, 0.50)), ms(pct(rep.ttft, 0.95)), ms(pct(rep.ttft, 0.99)),
			ms(pct(rep.total, 0.50)), ms(pct(rep.total, 0.95)), ms(pct(rep.total, 0.99)),
		)
		if rep.sample != "" {
			fmt.Fprintf(os.Stderr, "%s sample error: %s\n", j.name, rep.sample)
		}
	}
}

type job struct {
	name, method, path, key, auth, body string
}

type report struct {
	ok, fail    int
	ttft, total []time.Duration
	sample      string
}

func warm(client *http.Client, base string, j job) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, _, _ = once(ctx, client, base, j)
}

func run(client *http.Client, base string, j job, n, conc int) report {
	if conc < 1 {
		conc = 1
	}
	sem := make(chan struct{}, conc)
	var mu sync.Mutex
	var wg sync.WaitGroup
	rep := report{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			ttft, total, status, err := once(ctx, client, base, j)
			mu.Lock()
			defer mu.Unlock()
			if err != nil || status != http.StatusOK {
				rep.fail++
				if rep.sample == "" {
					if err != nil {
						rep.sample = err.Error()
					} else {
						rep.sample = fmt.Sprintf("status %d", status)
					}
				}
				return
			}
			rep.ok++
			rep.ttft = append(rep.ttft, ttft)
			rep.total = append(rep.total, total)
		}()
	}
	wg.Wait()
	sort.Slice(rep.ttft, func(i, j int) bool { return rep.ttft[i] < rep.ttft[j] })
	sort.Slice(rep.total, func(i, j int) bool { return rep.total[i] < rep.total[j] })
	return rep
}

func once(ctx context.Context, client *http.Client, base string, j job) (ttft, total time.Duration, status int, err error) {
	req, err := http.NewRequestWithContext(ctx, j.method, strings.TrimRight(base, "/")+j.path, strings.NewReader(j.body))
	if err != nil {
		return 0, 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Mock-Tokens", "8")
	req.Header.Set("X-Mock-First-Delay", "20")
	req.Header.Set("X-Mock-Chunk-Delay", "5")
	if j.auth == "x-api-key" {
		req.Header.Set("x-api-key", j.key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+j.key)
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return 0, 0, 0, err
	}
	defer res.Body.Close()
	buf := make([]byte, 1)
	if _, err := res.Body.Read(buf); err != nil && err != io.EOF {
		return 0, time.Since(start), res.StatusCode, err
	}
	ttft = time.Since(start)
	_, _ = io.Copy(io.Discard, res.Body)
	return ttft, time.Since(start), res.StatusCode, nil
}

func pct(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

func ms(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

func readEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, sc.Err()
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
