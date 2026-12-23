package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/past5/communitytokens.org/internal/store"
)

const (
	maxBoxDisplayName = 64
	maxBoxLocation    = 64
	maxBoxDescription = 160
)

// updateBoxProfile lets an enrolled box owner update their own box's declared display_name,
// location (city), and description without re-enrolling (PATCH /api/boxes/{name}).
// Requires Authorization: Bearer <owner-key> belonging to the exact box being edited.
func (g *Gateway) updateBoxProfile(w http.ResponseWriter, r *http.Request) {
	sctx := context.WithoutCancel(r.Context())
	target := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	if !validBoxName(target) {
		writeError(w, http.StatusBadRequest, "invalid box name")
		return
	}
	owner, ok := g.authOwnerBox(sctx, w, r)
	if !ok {
		return
	}
	if owner.OwnerBox != target {
		writeError(w, http.StatusForbidden, "this owner key can only edit "+owner.OwnerBox)
		return
	}
	var req struct {
		DisplayName *string `json:"display_name"`
		Location    *string `json:"location"`
		Description *string `json:"description"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if req.DisplayName == nil && req.Location == nil && req.Description == nil {
		writeError(w, http.StatusBadRequest, "provide at least one of display_name, location, or description")
		return
	}
	var disp, loc, desc *string
	if req.DisplayName != nil {
		v := cleanBanterText(*req.DisplayName, maxBoxDisplayName)
		disp = &v
	}
	if req.Location != nil {
		v := cleanBanterText(*req.Location, maxBoxLocation)
		loc = &v
	}
	if req.Description != nil {
		v := cleanBanterText(*req.Description, maxBoxDescription)
		desc = &v
	}
	b, err := g.st.UpdateBoxProfile(sctx, target, disp, loc, desc)
	if errors.Is(err, store.ErrNoRows) {
		writeError(w, http.StatusNotFound, "unknown box")
		return
	}
	if err != nil {
		internalError(w, "update box profile", err)
		return
	}
	g.invalidateCardAgg(b.Name)
	g.board.mu.Lock()
	g.board.body = nil
	g.board.mu.Unlock()

	agg, err := g.cardAgg(sctx, b)
	if err != nil {
		internalError(w, "card", err)
		return
	}
	writeJSON(w, http.StatusOK, g.card(b, agg))
}
