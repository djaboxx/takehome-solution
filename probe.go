package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

type ProbeType string

const (
	ProbeTypeHTTP ProbeType = "http"
	ProbeTypeDNS  ProbeType = "dns"
	ProbeTypeTCP  ProbeType = "tcp"
)

type ProbeConfig struct {
	Type    ProbeType `yaml:"type"`
	Target  string    `yaml:"target"`
	Path    string    `yaml:"path"`
	Port    int       `yaml:"port"`
	Timeout int       `yaml:"timeout_ms"`
}

type FaultInjectionConfig struct {
	Type     string        `yaml:"type"`
	Trigger  string        `yaml:"trigger"`
	Duration int           `yaml:"duration_ms"`
	Params   map[string]string `yaml:"params"`
}

type SLOConfig struct {
	FailoverTimeMs  int `yaml:"failover_time_ms"`
	DropRatePercent float64 `yaml:"drop_rate_percent"`
	RecoveryTimeMs  int `yaml:"recovery_time_ms"`
}

type HarnessConfig struct {
	ProbingInterval int                   `yaml:"probing_interval_ms"`
	Probes          []ProbeConfig         `yaml:"probes"`
	FaultInjection  FaultInjectionConfig  `yaml:"fault_injection"`
	SLO             SLOConfig             `yaml:"slo"`
	TestDurationMs  int                   `yaml:"test_duration_ms"`
}

type ProbeResult struct {
	Timestamp   time.Time
	Success     bool
	LatencyMs   float64
	ProbeType   ProbeType
	Target      string
	ErrorMsg    string
}

type Metrics struct {
	mu                     sync.Mutex
	results                []ProbeResult
	failoverStartTime      *time.Time
	failoverEndTime        *time.Time
	successfulProbesBefore int
	failureCount           int
	successfulProbesAfter  int
	recoveryStartTime      *time.Time
	recoveryEndTime        *time.Time
}

func NewMetrics() *Metrics {
	return &Metrics{
		results: make([]ProbeResult, 0),
	}
}

func (m *Metrics) RecordResult(result ProbeResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append(m.results, result)
}

func (m *Metrics) Results() []ProbeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	dst := make([]ProbeResult, len(m.results))
	copy(dst, m.results)
	return dst
}

type FaultDriver interface {
	Inject(ctx context.Context) error
	Recover(ctx context.Context) error
}

type HTTPProber struct {
	client  *http.Client
	config  ProbeConfig
	metrics *Metrics
}

func NewHTTPProber(config ProbeConfig, metrics *Metrics) *HTTPProber {
	timeout := time.Duration(config.Timeout) * time.Millisecond
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	return &HTTPProber{
		client: &http.Client{
			Timeout: timeout,
		},
		config:  config,
		metrics: metrics,
	}
}

func (p *HTTPProber) Probe(ctx context.Context) {
	url := fmt.Sprintf("http://%s:%d%s", p.config.Target, p.config.Port, p.config.Path)
	start := time.Now()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		p.metrics.RecordResult(ProbeResult{
			Timestamp: start,
			Success:   false,
			ProbeType: ProbeTypeHTTP,
			Target:    p.config.Target,
			ErrorMsg:  err.Error(),
		})
		return
	}

	resp, err := p.client.Do(req)
	latency := time.Since(start)

	if err != nil {
		p.metrics.RecordResult(ProbeResult{
			Timestamp: start,
			Success:   false,
			LatencyMs: latency.Seconds() * 1000,
			ProbeType: ProbeTypeHTTP,
			Target:    p.config.Target,
			ErrorMsg:  err.Error(),
		})
		return
	}
	defer resp.Body.Close()
	io.ReadAll(resp.Body)

	success := resp.StatusCode >= 200 && resp.StatusCode < 300
	p.metrics.RecordResult(ProbeResult{
		Timestamp: start,
		Success:   success,
		LatencyMs: latency.Seconds() * 1000,
		ProbeType: ProbeTypeHTTP,
		Target:    p.config.Target,
	})
}

type DNSProber struct {
	config  ProbeConfig
	metrics *Metrics
}

func NewDNSProber(config ProbeConfig, metrics *Metrics) *DNSProber {
	return &DNSProber{
		config:  config,
		metrics: metrics,
	}
}

func (p *DNSProber) Probe(ctx context.Context) {
	start := time.Now()
	r := &net.Resolver{}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.config.Timeout)*time.Millisecond)
	defer cancel()

	_, err := r.LookupHost(ctx, p.config.Target)
	latency := time.Since(start)

	success := err == nil
	p.metrics.RecordResult(ProbeResult{
		Timestamp: start,
		Success:   success,
		LatencyMs: latency.Seconds() * 1000,
		ProbeType: ProbeTypeDNS,
		Target:    p.config.Target,
		ErrorMsg:  fmt.Sprintf("%v", err),
	})
}

type TCPProber struct {
	config  ProbeConfig
	metrics *Metrics
}

func NewTCPProber(config ProbeConfig, metrics *Metrics) *TCPProber {
	return &TCPProber{
		config:  config,
		metrics: metrics,
	}
}

func (p *TCPProber) Probe(ctx context.Context) {
	start := time.Now()
	target := fmt.Sprintf("%s:%d", p.config.Target, p.config.Port)

	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.config.Timeout)*time.Millisecond)
	defer cancel()

	dialer := &net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", target)
	latency := time.Since(start)

	if conn != nil {
		conn.Close()
	}

	success := err == nil
	p.metrics.RecordResult(ProbeResult{
		Timestamp: start,
		Success:   success,
		LatencyMs: latency.Seconds() * 1000,
		ProbeType: ProbeTypeTCP,
		Target:    p.config.Target,
		ErrorMsg:  fmt.Sprintf("%v", err),
	})
}

type Probers interface {
	Probe(ctx context.Context)
}

type TestRunner struct {
	config  *HarnessConfig
	metrics *Metrics
	logger  *log.Logger
}

func NewTestRunner(config *HarnessConfig) *TestRunner {
	return &TestRunner{
		config:  config,
		metrics: NewMetrics(),
		logger:  log.New(os.Stdout, "[probes] ", log.LstdFlags),
	}
}

func (tr *TestRunner) getProbersForConfig(config ProbeConfig) Probers {
	switch config.Type {
	case ProbeTypeHTTP:
		return NewHTTPProber(config, tr.metrics)
	case ProbeTypeDNS:
		return NewDNSProber(config, tr.metrics)
	case ProbeTypeTCP:
		return NewTCPProber(config, tr.metrics)
	default:
		return nil
	}
}

func (tr *TestRunner) Run(ctx context.Context, driver FaultDriver) (*TestResult, error) {
	testCtx, cancel := context.WithTimeout(ctx, time.Duration(tr.config.TestDurationMs)*time.Millisecond)
	defer cancel()

	probeInterval := time.Duration(tr.config.ProbingInterval) * time.Millisecond
	faultDuration := time.Duration(tr.config.FaultInjection.Duration) * time.Millisecond

	probeTicker := time.NewTicker(probeInterval)
	defer probeTicker.Stop()

	var faultInjectionTime time.Time
	var faultRecoveredTime *time.Time

	tr.logger.Printf("Starting test run with %d probe configs", len(tr.config.Probes))

	for {
		select {
		case <-testCtx.Done():
			goto finish
		case <-probeTicker.C:
			now := time.Now()

			if tr.config.FaultInjection.Trigger == "immediate" && faultInjectionTime.IsZero() {
				faultInjectionTime = now
				go func() {
					if err := driver.Inject(testCtx); err != nil {
						tr.logger.Printf("Fault injection error: %v", err)
					}
					time.Sleep(faultDuration)
					if err := driver.Recover(testCtx); err != nil {
						tr.logger.Printf("Fault recovery error: %v", err)
					}
					faultRecoveredTime = &now
				}()
			}

			for _, probeConfig := range tr.config.Probes {
				prober := tr.getProbersForConfig(probeConfig)
				if prober != nil {
					go prober.Probe(testCtx)
				}
			}
		}
	}

finish:
	return tr.analyzeResults(faultInjectionTime, faultRecoveredTime), nil
}

func (tr *TestRunner) analyzeResults(faultStart time.Time, faultEnd *time.Time) *TestResult {
	results := tr.metrics.Results()
	if len(results) == 0 {
		return &TestResult{Pass: false, Error: "no probe results collected"}
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].Timestamp.Before(results[j].Timestamp)
	})

	var failoverTime *time.Duration
	var dropRate float64
	var recoveryTime *time.Duration

	successBeforeFault := 0
	failureAfterFault := 0
	successAfterRecovery := 0

	for _, r := range results {
		if r.Timestamp.Before(faultStart) {
			if r.Success {
				successBeforeFault++
			}
		} else if faultEnd != nil && r.Timestamp.After(*faultEnd) {
			if r.Success {
				successAfterRecovery++
			}
		} else {
			if !r.Success {
				failureAfterFault++
			}
		}
	}

	totalAfterFault := 0
	for _, r := range results {
		if !r.Timestamp.Before(faultStart) && (faultEnd == nil || !r.Timestamp.After(*faultEnd)) {
			totalAfterFault++
		}
	}

	if totalAfterFault > 0 {
		dropRate = float64(failureAfterFault) / float64(totalAfterFault) * 100
	}

	var firstFailure *time.Time
	for _, r := range results {
		if r.Timestamp.After(faultStart) && !r.Success {
			firstFailure = &r.Timestamp
			break
		}
	}

	if firstFailure != nil {
		ft := firstFailure.Sub(faultStart)
		failoverTime = &ft
	}

	if faultEnd != nil {
		var firstSuccess *time.Time
		for _, r := range results {
			if r.Timestamp.After(*faultEnd) && r.Success {
				firstSuccess = &r.Timestamp
				break
			}
		}
		if firstSuccess != nil {
			rt := firstSuccess.Sub(*faultEnd)
			recoveryTime = &rt
		}
	}

	pass := true
	var reasons []string

	if failoverTime != nil && failoverTime.Milliseconds() > int64(tr.config.SLO.FailoverTimeMs) {
		pass = false
		reasons = append(reasons, fmt.Sprintf("failover time %dms exceeds SLO %dms", failoverTime.Milliseconds(), tr.config.SLO.FailoverTimeMs))
	}

	if dropRate > tr.config.SLO.DropRatePercent {
		pass = false
		reasons = append(reasons, fmt.Sprintf("drop rate %.2f%% exceeds SLO %.2f%%", dropRate, tr.config.SLO.DropRatePercent))
	}

	if recoveryTime != nil && recoveryTime.Milliseconds() > int64(tr.config.SLO.RecoveryTimeMs) {
		pass = false
		reasons = append(reasons, fmt.Sprintf("recovery time %dms exceeds SLO %dms", recoveryTime.Milliseconds(), tr.config.SLO.RecoveryTimeMs))
	}

	return &TestResult{
		Pass:          pass,
		FailoverTimeMs: failoverTime,
		DropRatePercent: dropRate,
		RecoveryTimeMs: recoveryTime,
		ProbeCount:    len(results),
		Reasons:       reasons,
	}
}

type TestResult struct {
	Pass            bool
	FailoverTimeMs  *time.Duration
	DropRatePercent float64
	RecoveryTimeMs  *time.Duration
	ProbeCount      int
	Reasons         []string
	Error           string
}

func (tr *TestResult) String() string {
	status := "PASS"
	if !tr.Pass {
		status = "FAIL"
	}
	output := fmt.Sprintf("Status: %s\nProbes: %d\nDrop Rate: %.2f%%\n", status, tr.ProbeCount, tr.DropRatePercent)
	if tr.FailoverTimeMs != nil {
		output += fmt.Sprintf("Failover Time: %dms\n", tr.FailoverTimeMs.Milliseconds())
	}
	if tr.RecoveryTimeMs != nil {
		output += fmt.Sprintf("Recovery Time: %dms\n", tr.RecoveryTimeMs.Milliseconds())
	}
	if len(tr.Reasons) > 0 {
		output += "Failures:\n"
		for _, r := range tr.Reasons {
			output += fmt.Sprintf("  - %s\n", r)
		}
	}
	return output
}
