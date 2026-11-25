package chat

import (
	"context"
	"testing"

	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
)

func TestAuditMetadataIdentityPriority(t *testing.T) {
	key := &models.APIKey{
		ID:  "key-1",
		Key: "zy_secret-client-key",
	}
	ctx := context.WithValue(context.Background(), middleware.ApiKeyContextKey, key)
	ctx = context.WithValue(ctx, middleware.ClientIPContextKey, "203.0.113.10")

	metadata := auditMetadataFromContext(ctx)
	if metadata.ClientIdentity != "zy_secr...-key" {
		t.Fatalf("expected masked API key identity, got %q", metadata.ClientIdentity)
	}
	if metadata.ClientIP != "203.0.113.10" || metadata.APIKeyID != "key-1" {
		t.Fatalf("unexpected request metadata: %+v", metadata)
	}

	adminKey := &models.APIKey{ID: "session-admin", Key: "tok"}
	adminCtx := context.WithValue(context.Background(), middleware.ApiKeyContextKey, adminKey)
	if got := auditMetadataFromContext(adminCtx).ClientIdentity; got != "Dashboard Admin" {
		t.Fatalf("expected Dashboard Admin identity, got %q", got)
	}
}
