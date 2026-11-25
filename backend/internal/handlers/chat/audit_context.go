package chat

import (
	"context"
	"strings"

	"zyrouter/backend/internal/handlerutil"
	"zyrouter/backend/internal/middleware"
)

// auditRequestMetadata is derived from the authenticated inbound request, not
// from the upstream provider connection. This distinction is important because
// UsageLogInfo.APIKey is the provider credential used for forwarding.
type auditRequestMetadata struct {
	ClientAPIKey   string
	APIKeyID       string
	ClientIdentity string
	ClientIP       string
}

// auditMetadataFromContext returns the inbound request identity from the
// authenticated API key or session.
func auditMetadataFromContext(ctx context.Context) auditRequestMetadata {
	key := middleware.GetAuthenticatedApiKeyFromContext(ctx)
	if key == nil {
		return auditRequestMetadata{ClientIP: middleware.GetClientIPFromContext(ctx)}
	}

	metadata := auditRequestMetadata{
		ClientAPIKey: strings.TrimSpace(key.Key),
		APIKeyID:     strings.TrimSpace(key.ID),
		ClientIP:     middleware.GetClientIPFromContext(ctx),
	}
	if key.ID == "session-admin" {
		metadata.ClientIdentity = "Dashboard Admin"
	} else if key.ID == "local-loopback" {
		metadata.ClientIdentity = "Local Loopback Client"
	} else {
		metadata.ClientIdentity = handlerutil.SanitizeClientIdentity(metadata.ClientAPIKey, metadata.APIKeyID)
	}
	return metadata
}
