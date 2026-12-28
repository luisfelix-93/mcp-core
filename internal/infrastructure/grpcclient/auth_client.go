package grpcclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mcp-core/internal/domain"
	"mcp-core/internal/infrastructure/resilience"
	pb "mcp-core/pkg/pb/auth"
	"time"

	"github.com/sony/gobreaker"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
)

type AuthGRPCClient struct {
	cliient pb.AuthServiceClient
	conn    *grpc.ClientConn
	cb      *gobreaker.CircuitBreaker
}

/*
NewAuthGRPCCLient conecta ao Microsserviço de Auth no Kubernetes
O target será algo como "auth-service.auth.svc.cluster.local:50051"
*/

func NewAuthGRPCCLient(target string, opts ...grpc.DialOption) (*AuthGRPCClient, error) {
	dialOpts := append([]grpc.DialOption{grpc.WithInsecure()}, opts...)
	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, err
	}
	return &AuthGRPCClient{
		cliient: pb.NewAuthServiceClient(conn),
		conn:    conn,
		cb: resilience.NewCircuitBreaker("auth-grpc",
			resilience.WithConsecutiveFailures(3),
			resilience.WithTimeout(15*time.Second),
		),
	}, nil
}

func (c *AuthGRPCClient) Validate(ctx context.Context, token string) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	res, err := c.cb.Execute(func() (any, error) {
		req := &pb.APIKeyRequest{
			ApiKey: token,
		}
		return c.cliient.ValidateAPIKey(ctx, req)
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			return false, "", resilience.ErrCircuitOpen
		}
		return false, "", err
	}

	resp := res.(*pb.ValidateResponse)
	return resp.IsValid, resp.TenantId, nil
}

func (c *AuthGRPCClient) AuthorizeToolExecution(ctx context.Context, token string, toolName string, cost float64) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	res, err := c.cb.Execute(func() (any, error) {
		req := &pb.AuthorizeToolRequest{
			ApiKey:   token,
			ToolName: toolName,
			Cost:     cost,
		}
		return c.cliient.AuthorizeToolExecution(ctx, req)
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			return false, "", resilience.ErrCircuitOpen
		}
		return false, "", err
	}

	resp := res.(*pb.AuthorizeToolResponse)
	if !resp.IsValid {
		return false, "", fmt.Errorf("authorization failed: %s", resp.ErrorMessage)
	}

	return true, resp.ToolConfigJson, nil
}

func (c *AuthGRPCClient) ListIntegrations(ctx context.Context, token string) ([]domain.IntegrationInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	res, err := c.cb.Execute(func() (any, error) {
		req := &pb.ListIntegrationsRequest{
			ApiKey: token,
		}
		return c.cliient.ListTenantIntegrations(ctx, req)
	})

	if err != nil {
		if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
			return nil, resilience.ErrCircuitOpen
		}
		return nil, err
	}

	resp := res.(*pb.ListIntegrationsResponse)
	var results []domain.IntegrationInfo
	for _, item := range resp.Integrations {
		results = append(results, domain.IntegrationInfo{
			ToolName:    item.ToolName,
			IsActive:    item.IsActive,
			Description: item.Description,
		})
	}

	return results, nil
}

func (c *AuthGRPCClient) LogMCPRequest(entry domain.AuditLogEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := c.cb.Execute(func() (any, error) {
		req := &pb.LogMCPRequestMsg{
			TenantId:        entry.TenantID,
			ApiKeyPrefix:    entry.ApiKeyPrefix,
			SessionId:       entry.SessionID,
			Method:          entry.Method,
			ToolName:        entry.ToolName,
			Status:          entry.Status,
			ErrorMessage:    entry.ErrorMessage,
			DurationMs:      entry.DurationMs,
			InputArguments:  entry.InputArguments,
			ResponseContent: entry.ResponseContent,
		}
		return c.cliient.LogMCPRequest(ctx, req)
	})

	if err != nil {
		slog.Warn("⚠️ [Audit] Erro ao enviar log MCP via gRPC protegido por circuit breaker", slog.Any("error", err))
	}
}

func (c *AuthGRPCClient) CheckHealth(ctx context.Context) error {
	if c.conn == nil {
		return fmt.Errorf("grpc connection is nil")
	}
	state := c.conn.GetState()
	if state == connectivity.TransientFailure || state == connectivity.Shutdown {
		return fmt.Errorf("grpc connection in unhealthy state: %s", state.String())
	}
	return nil
}
