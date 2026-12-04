# HA Failover & Chaos Probe Harness

A production-ready, declarative test framework in Go for validating active/passive high-availability failover behavior against service level objectives (SLOs). Runs sub-second multi-protocol probes (HTTP/DNS/TCP), injects configurable faults via pluggable drivers, measures failover time, packet drop rate, and recovery time, and validates against SLO thresholds.

## Features

- **Declarative YAML Configuration**: Fully configurable probe schedules, fault injection, and SLO thresholds
- **Multi-Protocol Probing**: HTTP, DNS, and TCP probes running in parallel at configurable intervals
- **Pluggable Fault Drivers**: Network fault driver (iptables-based) and mock driver for testing
- **Precise Failover Metrics**:
  - Failover time: latency from fault injection to first probe failure
  - Drop rate: percentage of failed probes during fault injection window
  - Recovery time: latency from fault recovery to first successful probe
- **SLO Validation**: Automated pass/fail determination against configured thresholds
- **Thread-Safe Metrics Collection**: Concurrent probe execution with synchronized result aggregation
- **Sub-millisecond Probe Timing**: Accurate latency measurement for all probe types

## Architecture

### Core Components

```
┌─────────────────┐
│   Config YAML   │
└────────┬────────┘
         │
    ┌────▼─────────────────────────────┐
    │     TestRunner                   │
    │  (Orchestrates probes & faults)  │
    └────┬────────┬────────┬───────────┘
         │        │        │
    ┌────▼─┐ ┌───▼──┐ ┌───▼────┐
    │ HTTP │ │ DNS  │ │  TCP   │
    │Prober│ │Prober│ │Prober  │
    └────┬─┘ └───┬──┘ └───┬────┘
         │       │        │
    ┌────▼───────▼────────▼────┐
    │    Metrics (Thread-Safe)  │
    │  Results Collection       │
    └─────────┬────────────────┘
              │
    ┌─────────▼──────────────┐
    │ Result Analysis        │
    │ (SLO Validation)       │
    └────────┬───────────────┘
             │
    ┌────────▼──────────┐
    │  Test Result      │
    │  (Pass/Fail)      │
    └───────────────────┘

Fault Injection Path:
  Config → FaultDriver (Network/Mock) → Inject() → [fault window] → Recover()
```

### Design Decisions

1. **Concurrent Probe Execution**: All probes for a given interval run in parallel goroutines to maximize throughput and minimize measurement overhead.

2. **Metric Collection**: Results are recorded with nanosecond-precision timestamps, then sorted and analyzed post-run to identify exact transition points (failure, recovery).

3. **Pluggable Drivers**: The `FaultDriver` interface allows swapping between real network manipulation (iptables/tc) and mock implementations, enabling local testing without root privileges.

4. **Passive Fault Timing**: Fault injection trigger is "immediate" (at test start), with recovery automatically scheduled after `duration_ms`. This simplifies the model—no need for complex external signals.

5. **SLO Thresholds**: Three independent metrics (failover, drop rate, recovery) are measured and validated separately, providing granular insight into failure modes.

6. **Context-Based Cancellation**: Uses Go's standard `context` for clean shutdown and timeout handling across all goroutines.

## Configuration

Configuration is YAML-based with the following structure:

```yaml
probing_interval_ms: 50          # Interval between probe batches
test_duration_ms: 2000           # Total test duration

probes:
  - type: http                   # or: dns, tcp
    target: localhost
    port: 8080
    path: /health                # HTTP only
    timeout_ms: 5000             # Individual probe timeout

fault_injection:
  type: network                  # or: mock
  trigger: immediate             # Inject at test start
  duration_ms: 500               # How long fault lasts
  params:
    type: packet_loss            # Fault type: packet_loss, latency, connection_refused
    target: "127.0.0.1"          # Target to fault

slo:
  failover_time_ms: 300          # Max time to detect failure
  drop_rate_percent: 25.0        # Max acceptable drop rate during fault
  recovery_time_ms: 300          # Max time to recover after fault
```

## Setup & Usage

### Prerequisites

- Go 1.24+
- For network fault driver: Linux with `iptables` and `tc` (requires root/sudo)
- Docker & docker-compose (optional, for local HA testing)

### Build

```bash
cd /Users/darnold/git/takehome-solution
go build -o ha-failover-probe
```

### Run Tests

```bash
go test -v ./...
```

### Run Probe Harness

**Mock mode (no root required):**
```bash
./ha-failover-probe -config test-config.yaml -mock
```

**Network mode (requires root, needs real HA infrastructure):**
```bash
sudo ./ha-failover-probe -config example-config.yaml
```

### Local HA Testing with Docker Compose

Start the HA stack:
```bash
docker-compose up -d
```

Run probes against the proxy (which load-balances between primary/secondary):
```bash
./ha-failover-probe -config test-config.yaml -mock
```

Inspect container logs:
```bash
docker-compose logs -f proxy
docker-compose logs -f primary
docker-compose logs -f secondary
```

Tear down:
```bash
docker-compose down
```

## Implementation Details

### Probe Workflow

1. **Configuration Parse**: YAML unmarshaled into typed structs
2. **Runner Creation**: One `TestRunner` per test, with dedicated `Metrics` instance
3. **Probe Loop**: `ProbingInterval` ticker fires, triggering parallel probe execution
   - Each probe type creates appropriate prober (HTTP/DNS/TCP)
   - Probers execute asynchronously, recording results with timestamps
4. **Fault Injection**: At `trigger="immediate"`, driver injects fault and schedules recovery after `duration_ms`
5. **Analysis**: Post-run, results are sorted by timestamp and analyzed to extract metrics

### Failover Detection Algorithm

```go
// Pseudo-code
successBeforeFault := count(results where timestamp < faultStart && success)
firstFailure := first(results where timestamp >= faultStart && !success)
failoverTime := firstFailure.timestamp - faultStart

// Drop rate during fault window
failuresDuring := count(results where faultStart <= timestamp < faultEnd && !success)
totalDuring := count(results where faultStart <= timestamp < faultEnd)
dropRate := (failuresDuring / totalDuring) * 100

// Recovery detection
firstSuccess := first(results where timestamp >= faultEnd && success)
recoveryTime := firstSuccess.timestamp - faultEnd
```

### Thread Safety

- `Metrics` struct uses `sync.Mutex` to guard result slice
- Each prober executes in its own goroutine; only calls `metrics.RecordResult()`
- Results are immutable once recorded (no updates)
- Final analysis reads snapshot of all results after test completes (no concurrent modification)

### Error Handling

- **Probe Errors**: Recorded as failed result with error message, test continues
- **Fault Driver Errors**: Logged but non-fatal; test completes with partial metrics
- **Context Timeout**: Test terminates cleanly after `TestDurationMs`, all goroutines exit via context cancellation
- **SLO Violations**: Captured in `TestResult.Reasons` for post-run analysis

## Test Coverage

Unit tests cover:
- **HTTP Prober**: Success/failure cases, latency measurement
- **DNS Prober**: Localhost lookup, invalid domain failure
- **TCP Prober**: Connection success/timeout
- **Metrics**: Concurrent recording, snapshot retrieval
- **Mock Fault Driver**: Inject/recover state transitions
- **Analysis**: Result sorting, SLO threshold evaluation

Run with:
```bash
go test -v -race ./...
```

## Example Output

```
Status: PASS
Probes: 45
Drop Rate: 15.00%
Failover Time: 120ms
Recovery Time: 95ms
```

or

```
Status: FAIL
Probes: 40
Drop Rate: 60.00%
Failover Time: 500ms
Recovery Time: 400ms
Failures:
  - failover time 500ms exceeds SLO 300ms
  - drop rate 60.00% exceeds SLO 25.00%
  - recovery time 400ms exceeds SLO 300ms
```

## Tradeoffs & Next Steps

### Tradeoffs Made

1. **Passive Fault Trigger Only**: Currently supports only immediate injection at test start. Future versions could add event-based triggers (e.g., "inject when first success observed") for more complex failure scenarios.

2. **Single Fault Window**: One fault injection per test run. Real chaos testing often requires multiple independent faults. Solution: Run multiple tests sequentially or extend config to support fault schedules.

3. **Host-Local Testing Only**: Network driver uses iptables on localhost; doesn't simulate wide-area network faults or container isolation. For distributed HA, integrate with fault injection proxies (Envoy, Linkerd) or cloud-native tools (Chaos Mesh, Gremlin).

4. **SLO Aggregation**: Drop rate is calculated as simple percentage. Production systems might require percentile-based thresholds (e.g., p99 latency) or time-windowed analysis. Extensible via `TestResult` enrichment.

5. **No Persistent State**: Results are in-memory only. For CI/CD integration, extend output to JSON/Prometheus format and persist to external systems.

### Production Next Steps

1. **Distributed Chaos**: Integrate with Envoy/Istio fault injection API for multi-service failover testing.
2. **Result Persistence**: Export to Prometheus, InfluxDB, or S3 for historical trend analysis.
3. **Declarative Scheduling**: YAML support for multi-fault sequences, time-shifted injection, and parametric sweeps.
4. **Custom Probe Logic**: Plugin architecture for domain-specific health checks (gRPC, WebSocket, database queries).
5. **Integration Tests**: Git hooks + CI/CD to auto-run harness on PR merge, auto-rollback on SLO violation.
6. **Multi-Region Validation**: Parallel test runners for geographic redundancy testing.

## License

Provided as-is for evaluation purposes.
