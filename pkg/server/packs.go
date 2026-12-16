package server

import (
	"errors"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/packs"
)

// ------------------------------------------------------------------ admin API

// withPacks answers 503 when the server has no packs directory.
func (s *Server) withPacks(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.packs == nil {
			httpError(w, http.StatusServiceUnavailable, "art packs need a data directory (--data)")
			return
		}
		h(w, r)
	}
}

func (s *Server) getPacks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.packs.List())
}

func (s *Server) postPack(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	switch ct {
	case "application/zip", "application/x-zip-compressed", "application/octet-stream":
	default:
		httpError(w, http.StatusUnsupportedMediaType, "send the pack as a .zip file (Content-Type: application/zip)")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, packs.MaxZipBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpError(w, http.StatusRequestEntityTooLarge, "the zip is larger than 8 MiB")
		} else {
			httpError(w, http.StatusBadRequest, "could not read the upload")
		}
		return
	}
	replace := r.URL.Query().Get("replace") == "1"
	in, err := s.packs.Install(body, replace)
	var ve *packs.Error
	var ee *packs.ExistsError
	switch {
	case errors.As(err, &ee):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ee.Error(), "id": ee.ID})
		return
	case errors.As(err, &ve):
		httpError(w, http.StatusBadRequest, ve.Msg)
		return
	case err != nil:
		s.storeError(w, "install pack", err)
		return
	}
	s.log.Info("art pack installed", "id", in.ID, "hash", in.Hash, "replace", replace)
	s.settingsChanged() // the state carries the pack list; open TVs reload
	writeJSON(w, http.StatusCreated, in)
}

func (s *Server) deletePack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok, err := s.packs.Delete(id)
	if err != nil {
		s.storeError(w, "delete pack", err)
		return
	}
	if !ok {
		httpError(w, http.StatusNotFound, "no such pack")
		return
	}
	s.log.Info("art pack deleted", "id", id)
	s.settingsChanged() // the state carries the pack list; open TVs reload
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rescanPacks(w http.ResponseWriter, r *http.Request) {
	if err := s.packs.Scan(); err != nil {
		s.storeError(w, "rescan packs", err)
		return
	}
	s.settingsChanged() // the state carries the pack list; open TVs reload
	writeJSON(w, http.StatusOK, s.packs.List())
}

// ------------------------------------------------------------------ files

// servePackFile serves pack.json and the PNGs of valid installed packs at
// /packs/{id}/{file}. The route is behind tvGuard: a custom pack is the
// team's own work, and pack.json names it, so only a TV (or the settings
// page, through POST /admin/api/tv-pass) may read it, and a request
// without the key gets 401 before the pack is looked up, so it cannot tell
// which packs exist. The headers keep a browser from treating a file as
// anything but an image or JSON, and shared caches from keeping it.
func (s *Server) servePackFile(w http.ResponseWriter, r *http.Request) {
	if s.packs == nil {
		httpError(w, http.StatusNotFound, "no such pack file")
		return
	}
	id, name := r.PathValue("id"), r.PathValue("file")
	f, hash, ok := s.packs.Open(id, name)
	if !ok {
		httpError(w, http.StatusNotFound, "no such pack file")
		return
	}
	defer f.Close()
	h := w.Header()
	if name == "pack.json" {
		h.Set("Content-Type", "application/json")
	} else {
		h.Set("Content-Type", "image/png")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+hash+`"`)
	http.ServeContent(w, r, path.Base(name), time.Time{}, f)
}
