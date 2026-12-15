package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/store"
)

// Public sees the accepted annotations only; a caller with a key (or on this host) sees them all
const publicStatus = "accepted"

var annotationStatuses = map[string]bool{"suggested": true, "accepted": true, "rejected": true, "deleted": true,
	"lost": true}

// GetAnnotations: GET /cus/{uid}/annotations?kind=&status=&from=&to= -> the lesson's annotations with their texts,
// by time. status: a list (comma separated) or "all"; default accepted; other than accepted -- with a key or from
// this host (else 403). from / to: seconds, the annotations overlapping that span.
func (h *Handlers) GetAnnotations(w http.ResponseWriter, r *http.Request) {
	uid, ok := uidParam(w, r)
	if !ok {
		return
	}
	f, ok := h.annotationFilter(w, r)
	if !ok {
		return
	}
	out, err := h.Pipeline.Store.Annotations(uid, f)
	h.answerAnnotations(w, r, f, out, err)
}

// GetAnnotationsOf: GET /annotations?origin=&kind=&status=&from=&to= -> the annotations made from origin (a clip:
// mdb:<its unit uid>) in every lesson: where the clip is; the rest as GET /cus/{uid}/annotations
func (h *Handlers) GetAnnotationsOf(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.URL.Query().Get("origin"))
	if origin == "" {
		fail(w, http.StatusBadRequest, "origin: what the annotations were made from, e.g. mdb:<clip unit uid>")
		return
	}
	f, ok := h.annotationFilter(w, r)
	if !ok {
		return
	}
	out, err := h.Pipeline.Store.AnnotationsOf(origin, f)
	h.answerAnnotations(w, r, f, out, err)
}

func isPublic(f models.AnnotationFilter) bool {
	return len(f.Statuses) == 1 && f.Statuses[0] == publicStatus
}

func (h *Handlers) answerAnnotations(w http.ResponseWriter, r *http.Request, f models.AnnotationFilter,
	out []*models.Annotation, err error) {
	if err != nil {
		internal(w, r, err)
		return
	}
	if isPublic(f) {
		w.Header().Set(cacheControl, public)
	} else {
		w.Header().Set(cacheControl, fresh)
	}
	writeJSON(w, http.StatusOK, out)
}

// annotationFilter is the query's kind, status, from and to, or it answers 400 / 401 / 403 and returns false
func (h *Handlers) annotationFilter(w http.ResponseWriter, r *http.Request) (models.AnnotationFilter, bool) {
	ok := true
	q := r.URL.Query()
	f := models.AnnotationFilter{Kind: strings.TrimSpace(q.Get("kind")), To: -1}
	if f.Statuses, ok = h.annotationStatuses(w, r); !ok {
		return f, false
	}
	if s := q.Get("from"); s != "" {
		if f.From, ok = seconds(s); !ok {
			fail(w, http.StatusBadRequest, "from: seconds")
			return f, false
		}
	}
	if s := q.Get("to"); s != "" {
		if f.To, ok = seconds(s); !ok || f.To < f.From {
			fail(w, http.StatusBadRequest, "to: seconds, not before from")
			return f, false
		}
	}
	return f, true
}

// annotationStatuses is the query's status: a list (comma separated) or "all" (nil); default accepted; other than
// accepted -- with a key or from this host. Else it answers 400 / 401 / 403 and returns false.
func (h *Handlers) annotationStatuses(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	var out []string
	switch s := strings.TrimSpace(r.URL.Query().Get("status")); s {
	case "", publicStatus:
		return []string{publicStatus}, true
	case "all":
	default:
		for _, st := range strings.Split(s, ",") {
			st = strings.TrimSpace(st)
			if !annotationStatuses[st] {
				fail(w, http.StatusBadRequest, "status: all, or of suggested, accepted, rejected, deleted, lost")
				return nil, false
			}
			out = append(out, st)
		}
	}
	if _, ok := h.mayStart(w, r); !ok {
		return nil, false
	}
	return out, true
}

// annotation is the annotation of the path's id the caller may see, or it answers 400 / 404 and returns nil
func (h *Handlers) annotation(w http.ResponseWriter, r *http.Request) *models.Annotation {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, http.StatusBadRequest, "id: an annotation number")
		return nil
	}
	a, err := h.Pipeline.Store.GetAnnotation(id)
	if err != nil {
		internal(w, r, err)
		return nil
	}
	if a == nil || (a.Status != publicStatus && !h.trusted(r)) {
		fail(w, http.StatusNotFound, "no such annotation")
		return nil
	}
	if a.Status == publicStatus {
		w.Header().Set(cacheControl, public)
	} else {
		w.Header().Set(cacheControl, fresh)
	}
	return a
}

// GetAnnotation: GET /annotations/{id} -> the annotation with its texts; not accepted: 404 but with a key or from
// this host
func (h *Handlers) GetAnnotation(w http.ResponseWriter, r *http.Request) {
	if a := h.annotation(w, r); a != nil {
		writeJSON(w, http.StatusOK, a)
	}
}

// GetAnnotationRevisions: GET /annotations/{id}/revisions -> every state it had, the first first
func (h *Handlers) GetAnnotationRevisions(w http.ResponseWriter, r *http.Request) {
	a := h.annotation(w, r)
	if a == nil {
		return
	}
	revs, err := h.Pipeline.Store.AnnotationRevisions(a.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, revs)
}

// MaxAnnotationBody: bytes of an annotation written at once
const MaxAnnotationBody = 1 << 20

// AutoAnnotation is what PUT /cus/{uid}/annotations/auto answers: what was done and the annotation as stored
type AutoAnnotation struct {
	Result     string             `json:"result"` // created | updated | unchanged | kept
	Annotation *models.Annotation `json:"annotation"`
}

// PutAutoAnnotation: PUT /cus/{uid}/annotations/auto {kind, file_uid, start, end, origin, status, needs_review, data,
// texts} -> an automatic annotation (source auto; status suggested -- the default -- or accepted when sure) written: the lesson's one of that kind and origin is
// replaced while no person has touched it (store.PutAuto). With a key or from this host; 201 created, else 200.
func (h *Handlers) PutAutoAnnotation(w http.ResponseWriter, r *http.Request) {
	author, ok := h.mayStart(w, r)
	if !ok {
		return
	}
	uid, ok := uidParam(w, r)
	if !ok {
		return
	}
	a := new(models.Annotation)
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAnnotationBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(a); err != nil {
		fail(w, http.StatusBadRequest, "body: an annotation as JSON: "+err.Error())
		return
	}
	switch {
	case strings.TrimSpace(a.Kind) == "":
		fail(w, http.StatusBadRequest, "kind required")
		return
	case a.Origin == nil || strings.TrimSpace(*a.Origin) == "":
		fail(w, http.StatusBadRequest, "origin required: what the annotation is made from")
		return
	case !kmedia.UIDRe.MatchString(a.FileUID):
		fail(w, http.StatusBadRequest, "file_uid: the MDB file the time is on")
		return
	case a.Status != "" && !store.AutoStatuses[a.Status]:
		fail(w, http.StatusBadRequest, "status: suggested (the default) or accepted (sure, nothing to review)")
		return
	case a.Start < 0 || a.End < a.Start || math.IsInf(a.End, 0) || math.IsNaN(a.Start) || math.IsNaN(a.End):
		fail(w, http.StatusBadRequest, "start, end: seconds, start <= end")
		return
	}
	a.ID, a.CuUID = 0, uid
	if a.Author == nil || *a.Author == "" {
		a.Author = &author
	}
	result, err := h.Pipeline.Store.PutAuto(a)
	if err != nil {
		internal(w, r, err)
		return
	}
	if result == store.AutoKept {
		// the one a person touched; split into a few by a person: none
		stored := (*models.Annotation)(nil)
		if a.ID != 0 {
			if stored, err = h.Pipeline.Store.GetAnnotation(a.ID); err != nil {
				internal(w, r, err)
				return
			}
		}
		a = stored
	}
	w.Header().Set(cacheControl, fresh)
	status := http.StatusOK
	if result == store.AutoCreated {
		status = http.StatusCreated
	}
	writeJSON(w, status, AutoAnnotation{Result: result, Annotation: a})
}
