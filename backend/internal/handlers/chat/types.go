package chat

import (
	"net/http"
	"sync"

	"zyrouter/backend/internal/db"
	"zyrouter/backend/internal/handlers/shared"
	"zyrouter/backend/internal/modellimits"
	"zyrouter/backend/internal/proxy"
)

type comboStickyState struct {
	Index               int
	ConsecutiveUseCount int
	// ServingIndex is the model index currently owning the turn. Mid-turn
	// requests reuse it so a tool-use sequence stays on the same provider,
	// even after Index has advanced for the next turn.
	ServingIndex int
}

// ChatHandler handles /v1/chat/completions (OpenAI) and /v1/messages (Claude) endpoints.
type ChatHandler struct {
	rejectedParams sync.Map // provider, model and field -> time.Time
	efforts        effortBook
	Repo           *db.Repo
	Client         *http.Client
	TokenSaver     *shared.TokenSaverConfig
	stickyMu       sync.Mutex
	stickyState    map[string]*comboStickyState
	proxyRotState  map[string]int
	slots          accountSlots
	pool           accountPool
	Limits         *modellimits.Service
}

// Type aliases for shared types
type ModelInfo = shared.ModelInfo
type ConnectionData = shared.ConnectionData
type UsageLogInfo = shared.UsageLogInfo
type streamMetrics = shared.StreamMetrics
type upstreamError = proxy.UpstreamError
