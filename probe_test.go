package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHTTPProber_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer server.Close()

	host, port, _ := parseServerURL(server.URL)

	config := ProbeConfig{
		Type:    ProbeTypeHTTP,
		Target:  host,
		Port:    port,
		Path:    "/",
		Timeout: 5000,
	}

	metrics := NewMetrics()
	prober := NewHTTPProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if !results[0].Success {
		t.Errorf("Expected probe to succeed, got error: %s", results[0].ErrorMsg)
	}

	if results[0].LatencyMs <= 0 {
		t.Errorf("Expected positive latency, got %f", results[0].LatencyMs)
	}
}

func TestHTTPProber_Failure(t *testing.T) {
	config := ProbeConfig{
		Type:    ProbeTypeHTTP,
		Target:  "localhost",
		Port:    65432,
		Path:    "/",
		Timeout: 100,
	}

	metrics := NewMetrics()
	prober := NewHTTPProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if results[0].Success {
		t.Errorf("Expected probe to fail")
	}
}

func TestDNSProber_Success(t *testing.T) {
	config := ProbeConfig{
		Type:    ProbeTypeDNS,
		Target:  "localhost",
		Timeout: 5000,
	}

	metrics := NewMetrics()
	prober := NewDNSProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if !results[0].Success {
		t.Errorf("Expected DNS lookup to succeed, got: %s", results[0].ErrorMsg)
	}
}

func TestDNSProber_Failure(t *testing.T) {
	config := ProbeConfig{
		Type:    ProbeTypeDNS,
		Target:  "this-domain-definitely-does-not-exist-12345.invalid",
		Timeout: 100,
	}

	metrics := NewMetrics()
	prober := NewDNSProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if results[0].Success {
		t.Errorf("Expected DNS lookup to fail")
	}
}

func TestTCPProber_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	host, port, _ := parseServerURL(server.URL)

	config := ProbeConfig{
		Type:    ProbeTypeTCP,
		Target:  host,
		Port:    port,
		Timeout: 5000,
	}

	metrics := NewMetrics()
	prober := NewTCPProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if !results[0].Success {
		t.Errorf("Expected TCP probe to succeed, got error: %s", results[0].ErrorMsg)
	}
}

func TestTCPProber_Failure(t *testing.T) {
	config := ProbeConfig{
		Type:    ProbeTypeTCP,
		Target:  "localhost",
		Port:    65432,
		Timeout: 100,
	}

	metrics := NewMetrics()
	prober := NewTCPProber(config, metrics)
	prober.Probe(context.Background())

	results := metrics.Results()
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}

	if results[0].Success {
		t.Errorf("Expected TCP probe to fail")
	}
}

func TestMetrics_Recording(t *testing.T) {
	metrics := NewMetrics()

	result1 := ProbeResult{
		Timestamp: time.Now(),
		Success:   true,
		LatencyMs: 10.5,
		ProbeType: ProbeTypeHTTP,
		Target:    "localhost",
	}

	result2 := ProbeResult{
		Timestamp: time.Now().Add(100 * time.Millisecond),
		Success:   false,
		LatencyMs: 50.2,
		ProbeType: ProbeTypeTCP,
		Target:    "example.com",
	}

	metrics.RecordResult(result1)
	metrics.RecordResult(result2)

	results := metrics.Results()
	if len(results) != 2 {
		t.Fatalf("Expected 2 results, got %d", len(results))
	}

	if !results[0].Success || results[1].Success {
		t.Errorf("Result success values mismatch")
	}
}

func TestMockFaultDriver(t *testing.T) {
	config := FaultInjectionConfig{
		Type:     "mock",
		Trigger:  "immediate",
		Duration: 100,
	}

	driver := NewMockFaultDriver(config)
	if driver.IsInjected() {
		t.Errorf("Expected injected=false initially")
	}

	if err := driver.Inject(context.Background()); err != nil {
		t.Fatalf("Inject failed: %v", err)
	}

	if !driver.IsInjected() {
		t.Errorf("Expected injected=true after Inject()")
	}

	if err := driver.Recover(context.Background()); err != nil {
		t.Fatalf("Recover failed: %v", err)
	}

	if driver.IsInjected() {
		t.Errorf("Expected injected=false after Recover()")
	}
}

func TestTestRunner_Analysis(t *testing.T) {
	config := &HarnessConfig{
		ProbingInterval: 50,
		Probes: []ProbeConfig{
			{
				Type:    ProbeTypeHTTP,
				Target:  "localhost",
				Port:    8080,
				Path:    "/",
				Timeout: 5000,
			},
		},
		FaultInjection: FaultInjectionConfig{
			Type:     "mock",
			Trigger:  "immediate",
			Duration: 100,
		},
		SLO: SLOConfig{
			FailoverTimeMs:  200,
			DropRatePercent: 20.0,
			RecoveryTimeMs:  200,
		},
		TestDurationMs: 500,
	}

	runner := NewTestRunner(config)

	now := time.Now()
	faultStart := now.Add(100 * time.Millisecond)
	faultEnd := now.Add(300 * time.Millisecond)

	for i := 0; i < 10; i++ {
		runner.metrics.RecordResult(ProbeResult{
			Timestamp: now.Add(time.Duration(i*50) * time.Millisecond),
			Success:   true,
			LatencyMs: 5.0,
			ProbeType: ProbeTypeHTTP,
			Target:    "localhost",
		})
	}

	result := runner.analyzeResults(faultStart, &faultEnd)

	if !result.Pass && len(result.Reasons) == 0 {
		t.Errorf("Expected test to pass or have reasons")
	}

	if result.ProbeCount != 10 {
		t.Errorf("Expected 10 probes, got %d", result.ProbeCount)
	}
}
