package sites

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/server/shared"
)

type migrationRequest struct {
	Direction string `json:"direction"`
	// The two directions have mutually exclusive fields. Preserve explicit nulls.
	IDs  json.RawMessage `json:"site_ids"`
	Size json.RawMessage `json:"size_bytes"`
}

func (m *migrations) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	team, err := uuid.Parse(r.PathValue("id"))
	actor := shared.GetUserIDFromContext(r)
	if err != nil || actor == uuid.Nil || !m.owned(ctx, team, actor) {
		http.Error(w, "Team owner required", http.StatusForbidden)
		return
	}
	rec := migrationRecord{Team: team, Actor: actor}
	id := r.PathValue("jobID")
	if id != "" {
		key, err := uuid.Parse(id)
		m.mu.Lock()
		found, ok := m.jobs[key]
		m.mu.Unlock()
		if err != nil || !ok || found.Team != team || found.Actor != actor || !time.Now().Before(found.Job.ExpiresAt) {
			http.NotFound(w, r)
			return
		}
		rec = found
	}
	read := func(body any) bool {
		if err := json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 64<<10), body); err != nil {
			http.Error(w, "Invalid migration request", http.StatusBadRequest)
			return false
		}
		return true
	}
	status := http.StatusConflict
	action := ""
	switch {
	case id == "" && r.Method == http.MethodPost:
		var req migrationRequest
		if !read(&req) {
			return
		}
		status = m.create(ctx, &rec, req)
		action = "created"
	case id == "":
		m.list(w, r, team, actor)
		return
	case r.Method == http.MethodDelete:
		m.mu.Lock()
		m.discard(rec.Job.ID)
		m.mu.Unlock()
		m.audit(r, rec, "discarded")
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPut:
		status = m.chunk(w, r, &rec)
	case r.Method == http.MethodPost && filepath.Base(r.URL.Path) == "validate":
		var validation *struct{}
		if !read(&validation) {
			return
		}
		if validation == nil {
			status = http.StatusBadRequest
			break
		}
		if rec.Job.Status == "uploading" && rec.Job.Received == rec.Job.Size {
			rec.Job.Status = "validating"
			status = m.run(rec, "uploading", m.validate)
			action = "validation_started"
		}
	case r.Method == http.MethodPost:
		var selection struct {
			IDs []uuid.UUID `json:"site_ids"`
		}
		if !read(&selection) {
			return
		}
		status = m.start(ctx, &rec, selection.IDs)
		action = "import_started"
	case filepath.Base(r.URL.Path) == "download":
		m.download(w, r, rec)
		return
	default:
		status = http.StatusOK
	}
	if status >= 400 {
		http.Error(w, http.StatusText(status), status)
		return
	}
	if action != "" {
		m.audit(r, rec, action)
	}
	shared.WriteJSON(ctx, w, status, rec.Job)
}

func (m *migrations) audit(r *http.Request, rec migrationRecord, action string) {
	m.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{ActorID: rec.Actor, TeamID: rec.Team, Action: "migration." + action, TargetType: "migration", TargetID: rec.Job.ID.String(), TargetLabel: rec.Job.Direction, Outcome: "success"})
}

func (m *migrations) list(w http.ResponseWriter, r *http.Request, team, actor uuid.UUID) {
	ctx := r.Context()
	sites, err := m.ctx.Store.ListSitesForTenant(ctx, team)
	if err != nil {
		http.Error(w, "Cannot list sites", http.StatusInternalServerError)
		return
	}
	available := make([]migrationSite, 0, len(sites))
	for _, s := range sites {
		available = append(available, migrationSite{ID: s.ID, Domain: s.Domain, Status: "ready"})
	}
	jobs := []migrationJob{}
	m.mu.Lock()
	for _, rec := range m.jobs {
		if rec.Actor == actor && rec.Team == team && time.Now().Before(rec.Job.ExpiresAt) {
			jobs = append(jobs, rec.Job)
		}
	}
	m.mu.Unlock()
	slices.SortFunc(jobs, func(a, b migrationJob) int { return b.CreatedAt.Compare(a.CreatedAt) })
	maxSites, days := m.limits(ctx, team)
	shared.WriteJSON(ctx, w, http.StatusOK, map[string]any{"jobs": jobs, "sites": available, "max_sites": maxSites, "retention_days": days})
}

func (m *migrations) create(ctx context.Context, r *migrationRecord, req migrationRequest) int {
	now := time.Now().UTC()
	job := migrationJob{ID: uuid.New(), CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour), Direction: req.Direction, Status: "uploading", Sites: []migrationSite{}}
	switch req.Direction {
	case "import":
		if req.IDs != nil || json.Unmarshal(req.Size, &job.Size) != nil || job.Size < 1 {
			return http.StatusBadRequest
		}
		if job.Size > m.limit {
			return http.StatusRequestEntityTooLarge
		}
		if database.CheckMigrationSpace(m.root, job.Size) != nil {
			return http.StatusInsufficientStorage
		}
	case "export":
		var ids []uuid.UUID
		if req.Size != nil || json.Unmarshal(req.IDs, &ids) != nil || len(ids) == 0 || len(ids) > 1000 {
			return http.StatusBadRequest
		}
		sites, err := m.ctx.Store.ListSitesForTenant(ctx, r.Team)
		if err != nil {
			return http.StatusInternalServerError
		}
		for _, s := range sites {
			if slices.Contains(ids, s.ID) {
				job.Sites = append(job.Sites, migrationSite{ID: s.ID, Domain: s.Domain, Status: "ready"})
			}
		}
		if len(job.Sites) != len(ids) {
			return http.StatusBadRequest
		}
		job.Status = "running"
	default:
		return http.StatusBadRequest
	}
	r.Job = job
	m.mu.Lock()
	defer m.mu.Unlock()
	remaining := m.limit
	for id, existing := range m.jobs {
		if existing.Team != r.Team {
			continue
		}
		if m.active[id] != nil && existing.Job.Direction == "export" {
			return http.StatusConflict
		}
		if existing.Job.Status != "completed" && !(existing.Job.Status == "failed" && len(existing.Captures) == 0) {
			remaining -= existing.Job.Size
		}
	}
	if remaining <= 0 || job.Size > remaining {
		return http.StatusInsufficientStorage
	}
	if err := os.MkdirAll(m.path(job.ID, ""), 0700); err != nil {
		return http.StatusInsufficientStorage
	}
	if job.Direction == "import" {
		if err := m.save(*r); err != nil {
			m.remove(job.ID)
			return http.StatusInsufficientStorage
		}
		return http.StatusCreated
	}
	code := m.launchLocked(*r, func(ctx context.Context, r *migrationRecord) error {
		sites, err := m.sourceSites(ctx, *r)
		if err != nil {
			return err
		}
		path := m.path(job.ID, archiveName)
		captures, err := m.ctx.TenantStores.WritePortableArchive(ctx, r.Team, r.Actor, sites, path, m.ctx.Config.DataPath, m.ctx.Config.Version, remaining)
		if err != nil {
			return err
		}
		if _, err = m.sourceSites(ctx, *r); err != nil {
			return err
		}
		stat, err := os.Stat(path)
		if err != nil {
			return err
		}
		r.Job.Size = stat.Size()
		for i, s := range captures {
			r.Job.Sites[i] = migrationSite{ID: s.ID, Domain: s.Domain, Rows: s.Rows, FirstDay: s.FirstDay, LastDay: s.LastDay, Status: "ready"}
		}
		r.Job.Status = "ready"
		return nil
	})
	if code >= 400 {
		m.remove(job.ID)
	}
	return code
}

func (m *migrations) sourceSites(ctx context.Context, r migrationRecord) ([]api.Site, error) {
	if !m.owned(ctx, r.Team, r.Actor) {
		return nil, database.ErrActiveTenantChanged
	}
	sites, err := m.ctx.Store.ListSitesForTenant(ctx, r.Team)
	if err != nil {
		return nil, err
	}
	allowed := make(map[uuid.UUID]api.Site, len(sites))
	for _, s := range sites {
		allowed[s.ID] = s
	}
	out := make([]api.Site, 0, len(r.Job.Sites))
	for _, s := range r.Job.Sites {
		current, ok := allowed[s.ID]
		if !ok || current.Domain != s.Domain {
			return nil, database.ErrActiveTenantChanged
		}
		out = append(out, current)
	}
	return out, nil
}

func (m *migrations) download(w http.ResponseWriter, r *http.Request, rec migrationRecord) {
	if rec.Job.Status != "ready" || rec.Job.Direction != "export" {
		http.NotFound(w, r)
		return
	}
	if _, err := m.sourceSites(r.Context(), rec); err != nil {
		http.Error(w, "Access changed", http.StatusForbidden)
		return
	}
	f, err := os.Open(m.path(rec.Job.ID, archiveName))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Disposition", `attachment; filename="sites.hitkeep.zip"`)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	m.audit(r, rec, "downloaded")
	http.ServeContent(w, r, archiveName, rec.Job.CreatedAt, f)
}

func (m *migrations) chunk(w http.ResponseWriter, r *http.Request, rec *migrationRecord) int {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		return http.StatusBadRequest
	}
	if rec.Job.Status != "uploading" || offset > rec.Job.Received {
		return http.StatusConflict
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil || int64(len(data)) > rec.Job.Size-offset {
		return http.StatusRequestEntityTooLarge
	}
	if len(data) == 0 {
		return http.StatusBadRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := rec.Job.ID
	current, ok := m.jobs[id]
	if !ok || current.Job.Received != rec.Job.Received || current.Job.Status != "uploading" {
		return http.StatusConflict
	}
	f, err := os.OpenFile(m.path(id, archiveName), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return http.StatusInsufficientStorage
	}
	defer f.Close()
	if offset < rec.Job.Received {
		old := make([]byte, len(data))
		if offset+int64(len(data)) > rec.Job.Received {
			return http.StatusConflict
		}
		if _, err = f.ReadAt(old, offset); err != nil || !bytes.Equal(old, data) {
			return http.StatusConflict
		}
		return http.StatusOK
	}
	if _, err = f.WriteAt(data, offset); err != nil {
		return http.StatusInsufficientStorage
	}
	rec.Job.Received += int64(len(data))
	if m.save(*rec) != nil {
		return http.StatusInsufficientStorage
	}
	return http.StatusOK
}

func (m *migrations) validate(ctx context.Context, r *migrationRecord) error {
	if err := database.CheckMigrationSpace(m.root, r.Job.Size); err != nil {
		return err
	}
	id := r.Job.ID
	captures, err := m.ctx.Store.StagePortableArchive(ctx, m.path(id, archiveName), m.path(id, stageName), m.limit)
	if err != nil {
		return err
	}
	_, days := m.limits(ctx, r.Team)
	sites := make([]migrationSite, len(captures))
	for i, item := range captures {
		sites[i], err = m.reviewSite(ctx, item, days)
		if err != nil {
			return err
		}
	}
	r.Job.Sites, r.Captures, r.Job.Status = sites, captures, "review"
	return nil
}

func (m *migrations) start(ctx context.Context, r *migrationRecord, ids []uuid.UUID) int {
	if len(ids) == 0 || len(ids) > 1000 {
		return http.StatusBadRequest
	}
	previous := r.Job.Status
	if r.Job.Direction != "import" || !slices.Contains([]string{"review", "partial", "failed"}, previous) || len(r.Captures) == 0 {
		return http.StatusConflict
	}
	selected := make([]int, 0, len(ids))
	for i, s := range r.Job.Sites {
		if slices.Contains(ids, s.ID) && s.Status != "completed" {
			selected = append(selected, i)
		}
	}
	if len(selected) != len(ids) {
		return http.StatusBadRequest
	}
	limit, days := m.limits(ctx, r.Team)
	for _, i := range selected {
		check, err := m.reviewSite(ctx, r.Captures[i], days)
		if err != nil {
			return http.StatusInternalServerError
		}
		if check.Status != "ready" {
			return http.StatusConflict
		}
	}
	if limit > 0 {
		sites, err := m.ctx.Store.ListSitesForTenant(ctx, r.Team)
		if err != nil {
			return http.StatusInternalServerError
		}
		if len(sites)+len(selected) > limit {
			return http.StatusConflict
		}
	}
	r.Job.Status = "running"
	return m.run(*r, previous, func(ctx context.Context, r *migrationRecord) error {
		blocked := false
		for _, i := range selected {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := r.Captures[i]
			maxSites, days := m.limits(ctx, r.Team)
			check, err := m.reviewSite(ctx, item, days)
			if err != nil {
				return err
			}
			item.RetentionDays = days
			if check.Status == "ready" {
				dest, err := m.ctx.TenantStores.RestorePortableSite(ctx, r.Team, r.Actor, item, m.path(r.Job.ID, stageName), maxSites)
				if err == nil {
					r.Job.Sites[i].NewID = dest
					r.Job.Sites[i].Status = "completed"
				} else {
					r.Job.Sites[i].Status = "failed"
				}
			} else {
				r.Job.Sites[i].Status = check.Status
				blocked = true
			}
			m.mu.Lock()
			if _, ok := m.jobs[r.Job.ID]; ok {
				err = m.save(*r)
			}
			m.mu.Unlock()
			if err != nil {
				return err
			}
		}
		r.Job.Status = importResult(r.Job.Sites, blocked)
		return nil
	})
}
