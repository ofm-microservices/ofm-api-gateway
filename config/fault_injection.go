package config

import "time"

// FaultInjectionConfig controls synthetic failures on outbound dependency
// calls. It is disabled unless explicitly enabled outside production.
type FaultInjectionConfig struct {
	Enabled     bool          `env:"FAULT_INJECTION_ENABLED" envDefault:"false"`
	Profile     string        `env:"FAULT_INJECTION_PROFILE" envDefault:"none"`
	Target      string        `env:"FAULT_INJECTION_TARGET" envDefault:"*"`
	Rate        float64       `env:"FAULT_INJECTION_RATE" envDefault:"0"` // Percentage from 0 to 100.
	Delay       time.Duration `env:"FAULT_INJECTION_DELAY" envDefault:"0s"`
	MaxFailures int64         `env:"FAULT_INJECTION_MAX_FAILURES" envDefault:"0"`
	TTL         time.Duration `env:"FAULT_INJECTION_TTL" envDefault:"0s"`
	TestToken   string        `env:"FAULT_INJECTION_TEST_TOKEN" envDefault:""`
}
