package config

// HTTPConfig defines the public HTTP listener for api-gateway.
type HTTPConfig struct {
	Host                 string `env:"HTTP_HOST" envDefault:"0.0.0.0"`
	Port                 int    `env:"HTTP_PORT" envDefault:"8080"`
	Environment          string `env:"APP_ENV" envDefault:"local"`
	FakeStripeEnabled    bool   `env:"STRIPE_FAKE_ENABLED" envDefault:"false"`
	PaymentWebhookSecret string `env:"STRIPE_PAYMENT_WEBHOOK_SECRET"`
	ConnectWebhookSecret string `env:"STRIPE_FREELANCER_ONBOARDING_WEBHOOK_SECRET"`
	FaultInjection       FaultInjectionConfig
	// JWTAccessSecret is passed to recovery middleware so injected failures
	// can still preserve the authenticated principal before route middleware.
	JWTAccessSecret string
}
