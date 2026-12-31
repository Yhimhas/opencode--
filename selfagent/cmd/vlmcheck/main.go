// Command vlmcheck validates local deployment settings without starting any services.
package main

import (
	"fmt"
	"os"

	"selfagent/internal/billing"
	"selfagent/internal/provider"
)

func main() {
	c, err := provider.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("offline=true mode=%s", c.Mode)
	if c.Mode == provider.Mock {
		fmt.Printf(" provider=glm vision=declared timeout=%s max_tokens=%d", c.Timeout, c.MaxTokens)
		fmt.Printf(" mock_budget_cents=%d mock_max_calls=%d mock_job_seconds=%d tariff=%s", c.Plan.Budget, c.Plan.MaxCalls, c.Plan.MaxAgeSeconds, billing.Tariff)
	}
	fmt.Println(" model_calls=0")
}
