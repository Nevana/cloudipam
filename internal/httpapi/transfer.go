package httpapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/service"
	"github.com/Nevana/cloudipam/internal/transfer"
)

// maxImport bounds an import file; MaxItems bounds its resources. Reading a
// file takes up to 20 times its size in memory, so files above bigImport are
// read one at a time.
const (
	maxImport = 20 << 20
	bigImport = 2 << 20
)

func (a *api) routeTransfer(h func(string, apiFunc)) {
	s := a.Service
	reading := make(chan struct{}, 1)
	h("POST /v1/import", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		var opt domain.ImportOptions
		var err error
		if opt.DryRun, err = boolParam(r, "dry_run"); err != nil {
			return err
		}
		if opt.IncludeIAM, err = boolParam(r, "include_iam"); err != nil {
			return err
		}
		switch q.Get("on_existing") {
		case "", "skip":
		case "update":
			opt.Update = true
		default:
			return malformed("on_existing must be skip or update")
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImport))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return malformed("the file is larger than %d MB", maxImport>>20)
			}
			return malformed("could not read the body: %v", err)
		}
		format, err := transfer.DetectFormat(q.Get("format"), q.Get("filename"), r.Header.Get("Content-Type"), data)
		if err != nil {
			return malformed("%v", err)
		}
		if len(data) > bigImport {
			select {
			case reading <- struct{}{}:
			case <-r.Context().Done():
				return r.Context().Err()
			}
		}
		items, err := transfer.Parse(format, data)
		if len(data) > bigImport {
			<-reading
		}
		if err != nil {
			return malformed("%s: %v", strings.ToUpper(format), err)
		}
		if len(items) > service.DirectImport {
			job, err := s.StartImport(r.Context(), format, items, opt)
			if err != nil {
				return err
			}
			w.Header().Set("Location", "/v1/import/"+job.ID)
			return writeJSON(w, http.StatusAccepted, job)
		}
		res, err := s.Import(r.Context(), format, items, opt)
		if err != nil {
			return err
		}
		status := http.StatusOK
		if !res.DryRun && !res.Applied {
			status = http.StatusUnprocessableEntity
		}
		return writeJSON(w, status, res)
	})
	h("GET /v1/import/{importId}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "importId", domain.Level("import"))
		if err != nil {
			return err
		}
		job, err := s.ImportJob(r.Context(), id)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		return writeJSON(w, http.StatusOK, job)
	})
	h("GET /v1/export", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		kind := domain.Level(q.Get("resource_kind"))
		if kind == "" {
			kind = domain.LevelRoot
		}
		if !domain.BindableLevels[kind] {
			return malformed("resource_kind must be one of root, org, block, stage, subnetwork")
		}
		id := strings.ToLower(q.Get("resource_id"))
		if kind != domain.LevelRoot && !domain.IsUUID(id) {
			return domain.NotFound(kind, id)
		}
		format := q.Get("format")
		if format == "" {
			format = "yaml"
		}
		format, err := transfer.DetectFormat(format, "", "", nil)
		if err != nil {
			return malformed("%v", err)
		}
		withIAM, err := boolParam(r, "include_iam")
		if err != nil {
			return err
		}
		doc, err := s.Export(r.Context(), kind, id, withIAM)
		if err != nil {
			return err
		}
		out, err := transfer.Encode(format, doc)
		if err != nil {
			return err
		}
		name := "cloudipam"
		if kind != domain.LevelRoot {
			name += "-" + string(kind)
		}
		w.Header().Set("Content-Type", transfer.ContentType[format])
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.%s"`, name, time.Now().UTC().Format("20060102"), format))
		w.Header().Set("Cache-Control", "private, no-store")
		_, err = w.Write(out) //nolint:gosec // served as an attachment with no-store, never rendered
		return err
	})
}
