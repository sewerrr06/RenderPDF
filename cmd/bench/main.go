// Command bench measures the raw Typst endpoint. It sends one cold request,
// followed by a concurrent warm run. It must only target an authorized server.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const template = `#let data = json(sys.inputs.at("data"))
#set text(size: 11pt)
#set page(margin: 2cm)
= #data.title
*Document:* #data.number \\
*Customer:* #data.customer \\
*Date:* #data.date

#data.description

#table(columns: (3fr, 1fr, 1fr), inset: 8pt,
  [Item], [Quantity], [Amount],
  [#data.item], [#data.quantity], [#data.amount],
)

Thank you / Дякуємо за співпрацю.`

type result struct {
	duration time.Duration
	err      error
}
type memory struct {
	mu        sync.Mutex
	peak      float64
	samples   int
	lastError string
}

func (m *memory) sample(client *http.Client, endpoint string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		m.recordError(err)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		m.recordError(err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.recordError(fmt.Errorf("metrics HTTP %d", resp.StatusCode))
		return
	}
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 4<<20))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "process_resident_memory_bytes ") || strings.HasPrefix(line, "process_resident_memory_bytes\t") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			value, err := strconv.ParseFloat(fields[1], 64)
			if err != nil || value < 0 {
				break
			}
			m.mu.Lock()
			if value > m.peak {
				m.peak = value
			}
			m.samples++
			m.mu.Unlock()
			return
		}
	}
	if err := scanner.Err(); err != nil {
		m.recordError(err)
	} else {
		m.recordError(fmt.Errorf("process_resident_memory_bytes not found"))
	}
}
func (m *memory) recordError(err error) { m.mu.Lock(); defer m.mu.Unlock(); m.lastError = err.Error() }

func render(client *http.Client, endpoint, key string, i int) result {
	data := map[string]any{"title": []string{"Invoice", "Service report", "Certificate"}[i%3], "number": fmt.Sprintf("DOC-%06d", i), "customer": []string{"Acme Ltd", "ТОВ Приклад", "Müller GmbH"}[i%3], "date": "2026-12-18", "description": fmt.Sprintf("Document %d: professional services and project delivery.", i), "item": "Consulting / Консультація", "quantity": strconv.Itoa(i%9 + 1), "amount": fmt.Sprintf("€%d.00", (i%9+1)*75)}
	body, err := json.Marshal(map[string]any{"content": template, "data": data})
	if err != nil {
		return result{err: err}
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return result{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", key)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return result{time.Since(start), err}
	}
	defer resp.Body.Close()
	pdf, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20+1))
	elapsed := time.Since(start)
	if err != nil {
		return result{elapsed, err}
	}
	if resp.StatusCode != http.StatusOK {
		return result{elapsed, fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	if len(pdf) > 20<<20 || !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.Contains(pdf, []byte("%%EOF")) {
		return result{elapsed, fmt.Errorf("invalid or oversized PDF")}
	}
	return result{duration: elapsed}
}
func percentile(sorted []time.Duration, percent int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)*percent+99)/100-1]
}
func main() {
	base := flag.String("url", "http://127.0.0.1:18080", "server base URL")
	n := flag.Int("n", 200, "number of warm documents (plus one cold request)")
	concurrency := flag.Int("c", 200, "maximum concurrent warm requests")
	flag.Parse()
	key := os.Getenv("RENDERPDF_API_KEY")
	u, err := url.Parse(*base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil || (u.Path != "" && u.Path != "/") || *n < 1 || *concurrency < 1 || key == "" {
		fmt.Fprintln(os.Stderr, "Provide a valid HTTP(S) server origin, positive -n and -c, and RENDERPDF_API_KEY.")
		os.Exit(2)
	}
	origin := strings.TrimRight(*base, "/")
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConns: *concurrency + 4, MaxIdleConnsPerHost: *concurrency + 4}}
	metricsClient := &http.Client{Timeout: 3 * time.Second}
	mem := &memory{}
	mem.sample(metricsClient, origin+"/metrics")
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				mem.sample(metricsClient, origin+"/metrics")
			case <-stop:
				return
			}
		}
	}()
	cold := render(client, origin+"/v1/render/typst", key, 0)
	jobs := make(chan int)
	results := make(chan result, *n)
	var workers sync.WaitGroup
	workersCount := *concurrency
	if workersCount > *n {
		workersCount = *n
	}
	start := time.Now()
	for w := 0; w < workersCount; w++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				results <- render(client, origin+"/v1/render/typst", key, i+1)
			}
		}()
	}
	for i := 0; i < *n; i++ {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	elapsed := time.Since(start)
	close(results)
	close(stop)
	<-done
	mem.sample(metricsClient, origin+"/metrics")
	var durations []time.Duration
	failures := 0
	errorsByKind := map[string]int{}
	for r := range results {
		if r.err != nil {
			failures++
			errorsByKind[r.err.Error()]++
			continue
		}
		durations = append(durations, r.duration)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	if cold.err != nil {
		fmt.Printf("Cold: FAILED (%v)\n", cold.err)
	} else {
		fmt.Printf("Cold: %v\n", cold.duration)
	}
	fmt.Printf("Warm: %d requests, concurrency %d, success %d, errors %d, elapsed %v\n", *n, workersCount, len(durations), failures, elapsed.Round(time.Millisecond))
	fmt.Printf("Successful throughput: %.2f documents/s\n", float64(len(durations))/elapsed.Seconds())
	if len(durations) > 0 {
		fmt.Printf("Successful latency: p50=%v p95=%v p99=%v\n", percentile(durations, 50), percentile(durations, 95), percentile(durations, 99))
	} else {
		fmt.Println("Latency percentiles: unavailable (no successful requests)")
	}
	for kind, count := range errorsByKind {
		fmt.Printf("  %s: %d\n", kind, count)
	}
	if mem.samples > 0 {
		fmt.Printf("Peak sampled process RSS: %.2f MiB (%d samples; 250ms interval)\n", mem.peak/1024/1024, mem.samples)
	} else {
		fmt.Printf("Process RSS: unavailable (%s)\n", mem.lastError)
	}
	fmt.Println("Memory stability: NOT ASSESSED (peak samples alone do not establish stability).")
	pass := cold.err == nil && failures == 0 && len(durations) > 0 && percentile(durations, 95) < 100*time.Millisecond
	if pass {
		fmt.Println("SLA PASS: cold succeeded, all warm PDFs valid, warm p95 < 100ms.")
	} else {
		fmt.Println("SLA FAIL: requires cold success, zero warm errors and warm p95 < 100ms.")
		os.Exit(1)
	}
}
