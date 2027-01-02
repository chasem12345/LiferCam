package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"lifercam/internal/store"
)

// After an answer on the Check page, the page the owner lands on says what was
// changed and offers to undo it. The address carries the change's number, so
// the line is still there after a reload.

// notice is the line at the top of a page; ID is what Undo takes back, 0 for a
// line with no button. Action is where Undo posts to, "" for the Check page's.
type notice struct {
	Text   string
	ID     int64
	Action string
}

var noticeParams = []string{"undo", "undone", "sounds", "left", "notheard", "putback", "deleted", "same"}

// noticeFor reads the line this request's address asks for, if any.
func (s *Server) noticeFor(r *http.Request) (*notice, error) {
	q := r.URL.Query()
	if n, err := s.heardNotice(q); n != nil || err != nil {
		return n, err
	}
	if id, err := strconv.ParseInt(q.Get("undo"), 10, 64); err == nil {
		c, ok, err := s.Store.ChangeByID(id)
		if err != nil || !ok {
			return nil, err
		}
		return &notice{Text: s.changeText(c), ID: c.ID}, nil
	}
	if n, err := strconv.Atoi(q.Get("deleted")); err == nil && n > 0 {
		return &notice{Text: plural(n, "visit", "visits") + " deleted."}, nil
	}
	if n, err := strconv.Atoi(q.Get("same")); err == nil && n >= 0 {
		return &notice{Text: "Nothing needed changing." + skippedText(n)}, nil
	}
	n, err := strconv.Atoi(q.Get("undone"))
	if err != nil || n < 0 {
		return nil, nil
	}
	text := "Undone."
	if n > 0 {
		text = "Undone. " + plural(n, "visit is", "visits are") + " back as before."
	}
	if k, err := strconv.Atoi(q.Get("sounds")); err == nil && k > 0 {
		text += " " + plural(k, "sound is", "sounds are") + " back as before."
	}
	if left, err := strconv.Atoi(q.Get("left")); err == nil && left > 0 {
		text += " " + plural(left, "thing", "things") + " you changed since then stayed as you set " + map[bool]string{true: "it.", false: "them."}[left == 1]
	}
	return &notice{Text: text}, nil
}

// changeText says what a change did.
func (s *Server) changeText(c store.Change) string {
	if c.Op.Kind == store.OpBulk {
		return s.bulkText(c)
	}
	from, to := s.name(c.Op.From), s.name(c.Op.To)
	visits := plural(c.Visits, "visit", "visits")
	var text string
	switch {
	case c.Op.Kind == store.OpNever:
		return from + " will never be named here."
	case c.Op.Kind == store.OpYes:
		text = "Yes, " + from + " comes here."
	case c.Op.Kind == store.OpHeardNo:
		text = "Took out " + plural(c.Heard, "sound", "sounds") + " of " + from + ": not this bird."
	case c.Visits == 0:
		text = "No visit of " + from + " was waiting."
	case c.Op.To == "":
		text = "Marked " + visits + " of " + from + " as not known."
	case c.Op.To == c.Op.From:
		text = "Confirmed " + visits + " of " + from + "."
	default:
		text = "Renamed " + visits + " of " + from + " to " + to + "."
	}
	if c.Op.Never {
		text += " " + from + " will never be named here."
	}
	return text
}

// withoutNotice is this page's own address without the line's parameters.
func withoutNotice(u *url.URL) string {
	q := u.Query()
	had := false
	for _, p := range noticeParams {
		had = had || q.Has(p)
		q.Del(p)
	}
	if !had {
		return u.RequestURI()
	}
	c := *u
	c.RawQuery = q.Encode()
	return c.RequestURI()
}

// redirectWith goes back to the form's next page with these parameters.
func redirectWith(w http.ResponseWriter, r *http.Request, params url.Values) {
	next := safeNext(r.PostFormValue("next"))
	if u, err := url.Parse(next); err == nil {
		q := u.Query()
		for _, p := range noticeParams {
			q.Del(p)
		}
		for k := range params {
			q.Set(k, params.Get(k))
		}
		u.RawQuery = q.Encode()
		next = u.String()
	}
	redirect(w, r, next)
}

// apply makes an answer from the Check page and returns to it with Undo.
func (s *Server) apply(w http.ResponseWriter, r *http.Request, op store.Op) {
	c, err := s.Store.ApplyChange(op)
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectWith(w, r, url.Values{"undo": {strconv.FormatInt(c.ID, 10)}})
}

func (s *Server) checkUndo(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil {
		s.refuse(w, r, "That is not a choice LiferCam knows.")
		return
	}
	u, err := s.Store.UndoChange(id)
	if errors.Is(err, store.ErrNoChange) {
		s.refuse(w, r, "That was already undone, or it is too long ago to undo.")
		return
	}
	if err != nil {
		s.storeFail(w, r, err)
		return
	}
	redirectWith(w, r, url.Values{"undone": {strconv.Itoa(u.Visits)}, "sounds": {strconv.Itoa(u.Heard)}, "left": {strconv.Itoa(u.Left)}})
}
