package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type FaultDriverFactory interface {
	Create(config FaultInjectionConfig) FaultDriver
}

type NetworkFaultDriver struct {
	config FaultInjectionConfig
	iptablesRules []string
}

func NewNetworkFaultDriver(config FaultInjectionConfig) *NetworkFaultDriver {
	return &NetworkFaultDriver{
		config:        config,
		iptablesRules: []string{},
	}
}

func (d *NetworkFaultDriver) Inject(ctx context.Context) error {
	faultType := d.config.Params["type"]
	target := d.config.Params["target"]

	switch faultType {
	case "packet_loss":
		return d.injectPacketLoss(target)
	case "latency":
		return d.injectLatency(target)
	case "connection_refused":
		return d.injectConnectionRefused(target)
	default:
		return fmt.Errorf("unknown fault type: %s", faultType)
	}
}

func (d *NetworkFaultDriver) Recover(ctx context.Context) error {
	for _, rule := range d.iptablesRules {
		args := []string{"iptables", "-D"}
		args = append(args, strings.Fields(rule)...)
		cmd := exec.CommandContext(ctx, "sudo", args...)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("failed to remove iptables rule: %v", err)
		}
	}
	d.iptablesRules = []string{}
	return nil
}

func (d *NetworkFaultDriver) injectPacketLoss(target string) error {
	rule := fmt.Sprintf("OUTPUT -d %s -j DROP", target)
	d.iptablesRules = append(d.iptablesRules, rule)
	args := []string{"iptables", "-I"}
	args = append(args, strings.Fields(rule)...)
	cmd := exec.Command("sudo", args...)
	return cmd.Run()
}

func (d *NetworkFaultDriver) injectLatency(target string) error {
	latency := d.config.Params["latency_ms"]
	rule := fmt.Sprintf("OUTPUT -d %s -j QUEUE", target)
	d.iptablesRules = append(d.iptablesRules, rule)
	cmd := exec.Command("sudo", "tc", "qdisc", "add", "dev", "lo", "root", "netem", "delay", latency+"ms")
	return cmd.Run()
}

func (d *NetworkFaultDriver) injectConnectionRefused(target string) error {
	rule := fmt.Sprintf("OUTPUT -d %s -j REJECT", target)
	d.iptablesRules = append(d.iptablesRules, rule)
	args := []string{"iptables", "-I"}
	args = append(args, strings.Fields(rule)...)
	cmd := exec.Command("sudo", args...)
	return cmd.Run()
}

type MockFaultDriver struct {
	injected bool
}

func NewMockFaultDriver(config FaultInjectionConfig) *MockFaultDriver {
	return &MockFaultDriver{
		injected: false,
	}
}

func (d *MockFaultDriver) Inject(ctx context.Context) error {
	d.injected = true
	return nil
}

func (d *MockFaultDriver) Recover(ctx context.Context) error {
	d.injected = false
	return nil
}

func (d *MockFaultDriver) IsInjected() bool {
	return d.injected
}
