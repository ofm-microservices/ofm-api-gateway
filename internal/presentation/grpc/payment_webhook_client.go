package grpc

import (
	"api-gateway/config"
	"github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
	checkout "github.com/ofm-microservices/ofm-common/proto/paymentcheckout/v1"
	connect "github.com/ofm-microservices/ofm-common/proto/paymentconnect/v1"
	grpcpkg "google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// PaymentWebhookClients exposes payment-service webhook commands to gateway adapters.
type PaymentWebhookClients interface {
	checkout.PaymentCheckoutServiceClient
	connect.PaymentOnboardingServiceClient
	Close() error
}

type paymentWebhookClients struct {
	checkout.PaymentCheckoutServiceClient
	connect.PaymentOnboardingServiceClient
	conn *grpcpkg.ClientConn
}

// NewPaymentWebhookClients creates the gRPC clients used by public webhook routes.
func NewPaymentWebhookClients(cfg config.PaymentServiceConfig) (PaymentWebhookClients, error) {
	conn, err := grpcpkg.NewClient(cfg.Address, grpcpkg.WithTransportCredentials(insecure.NewCredentials()), grpcpkg.WithUnaryInterceptor(metrics.UnaryClientInterceptor()))
	if err != nil {
		return nil, err
	}
	return &paymentWebhookClients{PaymentCheckoutServiceClient: checkout.NewPaymentCheckoutServiceClient(conn), PaymentOnboardingServiceClient: connect.NewPaymentOnboardingServiceClient(conn), conn: conn}, nil
}

func (c *paymentWebhookClients) Close() error { return c.conn.Close() }
