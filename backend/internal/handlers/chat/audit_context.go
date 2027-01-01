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
	ClientUser     string
	ClientIP       string
	ClientSource   string
	BansosID       string
}

// auditMetadataFromContext returns the inbound request identity from the
// authenticated API key or session.
func auditMetadataFromContext(ctx context.Context) auditRequestMetadata {
	key := middleware.GetAuthenticatedApiKeyFromContext(ctx)
	if key == nil {
		return auditRequestMetadata{
			ClientIP:     middleware.GetClientIPFromContext(ctx),
			ClientSource: middleware.GetClientSourceFromContext(ctx),
			ClientUser:   middleware.GetClientUserFromContext(ctx),
		}
	}

	metadata := auditRequestMetadata{
		ClientAPIKey: strings.TrimSpace(key.Key),
		APIKeyID:     strings.TrimSpace(key.ID),
		ClientUser:   middleware.GetClientUserFromContext(ctx),
		ClientIP:     middleware.GetClientIPFromContext(ctx),
		ClientSource: middleware.GetClientSourceFromContext(ctx),
		BansosID:     key.BansosID,
	}
	if key.ID == "session-admin" || key.ID == "session-labs" {
		metadata.ClientIdentity = "Dashboard Admin"
		if metadata.ClientUser == "" {
			metadata.ClientUser = "Admin"
		}
	} else if key.ID == "local-loopback" {
		metadata.ClientIdentity = "Local Loopback Client"
		if metadata.ClientUser == "" {
			metadata.ClientUser = "Localhost"
		}
	} else if key.Name != nil && strings.TrimSpace(*key.Name) != "" {
		metadata.ClientIdentity = strings.TrimSpace(*key.Name)
	} else {
		metadata.ClientIdentity = handlerutil.MaskCredential(metadata.ClientAPIKey)
	}
	return metadata
}
