package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"gopkg.in/yaml.v3"
)

func main() {
	configPath := flag.String("config", "", "Path to test config YAML")
	mockMode := flag.Bool("mock", false, "Use mock fault driver (no root required)")
	flag.Parse()

	if *configPath == "" {
		flag.Usage()
		os.Exit(1)
	}

	configData, err := os.ReadFile(*configPath)
	if err != nil {
		log.Fatalf("Failed to read config: %v", err)
	}

	var config HarnessConfig
	if err := yaml.Unmarshal(configData, &config); err != nil {
		log.Fatalf("Failed to parse config: %v", err)
	}

	runner := NewTestRunner(&config)

	var driver FaultDriver
	if *mockMode {
		driver = NewMockFaultDriver(config.FaultInjection)
	} else {
		driver = NewNetworkFaultDriver(config.FaultInjection)
	}

	ctx := context.Background()
	result, err := runner.Run(ctx, driver)
	if err != nil {
		log.Fatalf("Test failed: %v", err)
	}

	fmt.Println(result.String())

	if !result.Pass {
		os.Exit(1)
	}
}
