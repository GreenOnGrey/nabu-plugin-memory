package plugin

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"
)

// queryVector embeds a search query through the core model gateway when the
// installation has an embeddings model and vectors are available. A failure
// never breaks the search: it falls back to words only.
func (s *CommStore) queryVector(ctx context.Context, uid uuid.UUID, q string) (vec []float32, model string, ok bool) {
	if strings.TrimSpace(q) == "" || s.CoreURL == "" || s.Secret == "" {
		return nil, "", false
	}
	st, err := (&MemoryStore{Pool: s.Pool}).commSettings(ctx)
	if err != nil || st.Embeddings == nil || !st.VectorsAvailable || !st.Semantic {
		return nil, "", false
	}
	ans, err := coreEmbeddings(ctx, s.CoreURL, s.Secret, st.Embeddings.ConnectionID, st.Embeddings.Model, st.ThinkingOff, uid.String(), []string{q})
	if err != nil || len(ans.Embeddings) != 1 || len(ans.Embeddings[0]) == 0 {
		if err != nil {
			slog.WarnContext(ctx, "semantic search embedding failed, falling back to words", "err", err)
		}
		return nil, "", false
	}
	return ans.Embeddings[0], ans.Model, true
}
