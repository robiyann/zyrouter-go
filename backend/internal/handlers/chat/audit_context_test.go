package chat

import (
	"context"
	"testing"

	"zyrouter/backend/internal/middleware"
	"zyrouter/backend/internal/models"
)

func TestAuditMetadataIdentityPriority(t *testing.T) {
	named := "Hermes Production"
	namedKey := &models.APIKey{
		ID:   "key-named",
		Name: &named,
		Key:  "zy_secret-client-key",
	}
	namedCtx := context.WithValue(context.Background(), middleware.ApiKeyContextKey, namedKey)
	namedCtx = context.WithValue(namedCtx, middleware.ClientIPContextKey, "203.0.113.10")
	namedCtx = context.WithValue(namedCtx, middleware.ClientSourceContextKey, "Hermes")

	namedMeta := auditMetadataFromContext(namedCtx)
	if namedMeta.ClientIdentity != "Hermes Production" {
		t.Fatalf("expected API key name identity, got %q", namedMeta.ClientIdentity)
	}
	if namedMeta.ClientSource != "Hermes" {
		t.Fatalf("expected ClientSource Hermes, got %q", namedMeta.ClientSource)
	}
	if namedMeta.ClientIP != "203.0.113.10" || namedMeta.APIKeyID != "key-named" {
		t.Fatalf("unexpected named request metadata: %+v", namedMeta)
	}

	key := &models.APIKey{
		ID:  "key-1",
		Key: "zy_secret-client-key",
	}
	ctx := context.WithValue(context.Background(), middleware.ApiKeyContextKey, key)
	ctx = context.WithValue(ctx, middleware.ClientIPContextKey, "203.0.113.10")

	metadata := auditMetadataFromContext(ctx)
	if metadata.ClientIdentity != "zy_secr...-key" {
		t.Fatalf("expected masked API key fallback identity when name is empty, got %q", metadata.ClientIdentity)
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
