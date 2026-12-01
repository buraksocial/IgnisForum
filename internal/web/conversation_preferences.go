package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/buraksocial/IgnisForum/internal/repo"
	"github.com/go-chi/chi/v5"
)

func (srv *Server) loadMessageDraft(r *http.Request, d *pageData, owner, id uint64) {
	draft, err := srv.Repos.Conversations.Draft(owner, id)
	if err != nil {
		d.FormError = d.Locale.Text("conversation.draft_failed")
		return
	}
	d.MessageDraft = draft
	d.HasMessageDraft = draft != (repo.ConversationDraft{})
	switch r.URL.Query().Get("draft") {
	case "saved":
		d.FormNotice = d.Locale.Text("conversation.draft_saved")
	case "discarded":
		d.FormNotice = d.Locale.Text("conversation.draft_discarded")
	}
}

// updateMessageDraft handles explicit draft buttons without triggering send.
func (srv *Server) updateMessageDraft(w http.ResponseWriter, r *http.Request, owner, id uint64, draft repo.ConversationDraft) bool {
	locale := srv.uiLocale()
	var result string
	switch r.PostForm.Get("action") {
	case "", "send":
		return false
	case "save_draft":
		result = "saved"
	case "discard_draft":
		draft, result = repo.ConversationDraft{}, "discarded"
	default:
		http.Error(w, locale.Text("auth.bad_form"), http.StatusBadRequest)
		return true
	}
	if ok, retry := srv.D.RL.Allow("message-draft", itoa(owner), 30, time.Minute); !ok {
		srv.tooMany(w, r, retry)
		return true
	}
	switch err := srv.Repos.Conversations.SaveDraft(owner, id, draft); {
	case errors.Is(err, repo.ErrConversationAccess):
		srv.notFound(w, r)
	case errors.Is(err, repo.ErrConversationInput):
		http.Error(w, locale.Text("conversation.draft_invalid"), http.StatusBadRequest)
	case err != nil:
		http.Error(w, locale.Text("conversation.draft_failed"), http.StatusInternalServerError)
	default:
		path := "/conversations/new"
		if id != 0 {
			path = "/conversations/" + itoa(id)
		}
		http.Redirect(w, r, path+"?draft="+result, http.StatusSeeOther)
	}
	return true
}

func (srv *Server) setMessageBlock(w http.ResponseWriter, r *http.Request) {
	me := srv.requireAuth(w, r)
	if me == nil {
		return
	}
	locale := srv.uiLocale()
	if err := r.ParseForm(); err != nil || !csrfOK(r, r.PostForm.Get("csrf")) {
		srv.deny(w, r, locale.Text("auth.bad_csrf"))
		return
	}
	peer := parseID(chi.URLParam(r, "userID"))
	if user, ok := srv.D.Users.GetByID(peer); !ok || user.State != 0 || peer == me.ID {
		srv.notFound(w, r)
		return
	}
	action := r.PostForm.Get("action")
	if action != "block" && action != "unblock" {
		http.Error(w, locale.Text("auth.bad_form"), http.StatusBadRequest)
		return
	}
	if ok, retry := srv.D.RL.Allow("message-block", itoa(me.ID), 30, time.Minute); !ok {
		srv.tooMany(w, r, retry)
		return
	}
	if err := srv.Repos.Conversations.SetMessageBlock(me.ID, peer, action == "block"); err != nil {
		http.Error(w, locale.Text("conversation.block_failed"), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/members/"+itoa(peer), http.StatusSeeOther)
}
