// Package store persists repositories, mirrors and runs in SQLite (WAL).
//
// A successful build run is the attestation: (repo, kind=build, name=job, tree) with
// status=success means that tree was already built, wherever it ran.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Run statuses.
const (
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusSuccess  = "success"
	StatusFailed   = "failed"
	StatusSkipped  = "skipped"
	StatusCanceled = "canceled"
)

// Done reports whether a status is final.
func Done(status string) bool { return status != StatusQueued && status != StatusRunning }

// Run kinds.
const (
	KindBuild  = "build"
	KindDeploy = "deploy"
)

// ErrNotFound is returned for missing rows.
var ErrNotFound = errors.New("not found")

// Run is one execution (or reuse) of a job or deploy for a tree.
type Run struct {
	ID          string `json:"id"`
	PipelineID  string `json:"pipelineId,omitempty"`
	Repo        string `json:"repo"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Tree        string `json:"tree"`
	Commit      string `json:"commit"`
	Ref         string `json:"ref"`
	Platform    string `json:"platform"`
	Status      string `json:"status"`
	Runner      string `json:"runner"`
	ReusedFrom  string `json:"reusedFrom,omitempty"`
	ArtifactSHA string `json:"artifactSha256,omitempty"`
	Detail      string `json:"detail,omitempty"`
	CreatedAt   string `json:"createdAt"`
	StartedAt   string `json:"startedAt,omitempty"`
	FinishedAt  string `json:"finishedAt,omitempty"`
	// StepNames are the declared steps; Report is the JUnit summary (JSON) when the job has reports.
	StepNames []string        `json:"stepNames,omitempty"`
	Report    json.RawMessage `json:"report,omitempty"`
}

// MirrorResult is the outcome of pushing a ref to one mirror.
type MirrorResult struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Pipeline groups the runs triggered by one ref update (GitHub's "workflow run").
type Pipeline struct {
	ID         string         `json:"id"`
	Repo       string         `json:"repo"`
	Ref        string         `json:"ref"`
	Commit     string         `json:"commit"`
	Tree       string         `json:"tree"`
	Before     string         `json:"before,omitempty"`
	Trigger    string         `json:"trigger"` // push | rerun | dispatch | local
	Actor      string         `json:"actor"`
	Message    string         `json:"message"`
	Author     string         `json:"author"`
	Status     string         `json:"status"`
	Mirrors    []MirrorResult `json:"mirrors"`
	CreatedAt  string         `json:"createdAt"`
	FinishedAt string         `json:"finishedAt,omitempty"`
	// CancelRequested is set when someone cancels a pipeline that runs on a device:
	// `esteira run` polls it and stops its job.
	CancelRequested bool `json:"cancelRequested,omitempty"`
}

// Mirror is a remote that receives refs after the pipeline. Credentials are secret
// names resolved on the server, never stored in the repo.
type Mirror struct {
	Repo              string `json:"repo"`
	Name              string `json:"name"`
	URL               string `json:"url"`
	Kind              string `json:"kind"` // github | bitbucket | git
	SSHKeySecret      string `json:"sshKeySecret,omitempty"`
	StatusTokenSecret string `json:"statusTokenSecret,omitempty"`
}

// Store wraps the database.
type Store struct{ db *sql.DB }

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS repos (
  name TEXT PRIMARY KEY,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS mirrors (
  repo TEXT NOT NULL REFERENCES repos(name) ON DELETE CASCADE,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  kind TEXT NOT NULL,
  ssh_key_secret TEXT NOT NULL DEFAULT '',
  status_token_secret TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (repo, name)
);
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  repo TEXT NOT NULL,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  tree TEXT NOT NULL,
  commit_sha TEXT NOT NULL,
  ref TEXT NOT NULL DEFAULT '',
  platform TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  runner TEXT NOT NULL,
  reused_from TEXT NOT NULL DEFAULT '',
  artifact_sha TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS runs_key ON runs (repo, kind, name, tree, status);
CREATE INDEX IF NOT EXISTS runs_created ON runs (created_at);
CREATE TABLE IF NOT EXISTS pipelines (
  id TEXT PRIMARY KEY,
  repo TEXT NOT NULL,
  ref TEXT NOT NULL,
  commit_sha TEXT NOT NULL,
  tree TEXT NOT NULL,
  before_sha TEXT NOT NULL DEFAULT '',
  trigger TEXT NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  mirrors TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS pipelines_repo ON pipelines (repo, created_at);
`)
	if err != nil {
		return err
	}
	for _, col := range []string{"pipeline_id TEXT NOT NULL DEFAULT ''", "step_names TEXT NOT NULL DEFAULT '[]'", "report TEXT NOT NULL DEFAULT ''"} {
		if err := s.addColumn("runs", col); err != nil {
			return err
		}
	}
	if err := s.addColumn("pipelines", "cancel_requested INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err = s.db.Exec(`CREATE INDEX IF NOT EXISTS runs_pipeline ON runs (pipeline_id)`)
	return err
}

func (s *Store) addColumn(table, def string) error {
	name, _, _ := strings.Cut(def, " ")
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return err
		}
		if n == name {
			return nil
		}
	}
	_, err = s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + def)
	return err
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// NewID returns a random run id.
func NewID() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// AddRepo registers a repository name.
func (s *Store) AddRepo(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO repos(name, created_at) VALUES(?, ?)`, name, now())
	return err
}

// RepoExists reports whether a repo is registered.
func (s *Store) RepoExists(ctx context.Context, name string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE name = ?`, name).Scan(&n)
	return n > 0, err
}

// Repos lists repo names.
func (s *Store) Repos(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM repos ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// PutMirror inserts or replaces a mirror.
func (s *Store) PutMirror(ctx context.Context, m Mirror) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO mirrors(repo, name, url, kind, ssh_key_secret, status_token_secret)
VALUES(?, ?, ?, ?, ?, ?)`, m.Repo, m.Name, m.URL, m.Kind, m.SSHKeySecret, m.StatusTokenSecret)
	return err
}

// DeleteMirror removes a mirror.
func (s *Store) DeleteMirror(ctx context.Context, repo, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mirrors WHERE repo = ? AND name = ?`, repo, name)
	return err
}

// Mirrors lists the mirrors of a repo.
func (s *Store) Mirrors(ctx context.Context, repo string) ([]Mirror, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT repo, name, url, kind, ssh_key_secret, status_token_secret FROM mirrors WHERE repo = ? ORDER BY name`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mirror{}
	for rows.Next() {
		var m Mirror
		if err := rows.Scan(&m.Repo, &m.Name, &m.URL, &m.Kind, &m.SSHKeySecret, &m.StatusTokenSecret); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

const runCols = `id, repo, kind, name, tree, commit_sha, ref, platform, status, runner, reused_from, artifact_sha, detail, created_at, started_at, finished_at, pipeline_id, step_names, report`

func scanRun(sc interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var steps, rep string
	err := sc.Scan(&r.ID, &r.Repo, &r.Kind, &r.Name, &r.Tree, &r.Commit, &r.Ref, &r.Platform, &r.Status, &r.Runner,
		&r.ReusedFrom, &r.ArtifactSHA, &r.Detail, &r.CreatedAt, &r.StartedAt, &r.FinishedAt, &r.PipelineID, &steps, &rep)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	_ = json.Unmarshal([]byte(steps), &r.StepNames)
	if rep != "" {
		r.Report = json.RawMessage(rep)
	}
	return r, err
}

// InsertRun stores a new run, filling ID and CreatedAt when empty.
func (s *Store) InsertRun(ctx context.Context, r *Run) error {
	if r.ID == "" {
		r.ID = NewID()
	}
	if r.CreatedAt == "" {
		r.CreatedAt = now()
	}
	steps, _ := json.Marshal(nonNil(r.StepNames))
	_, err := s.db.ExecContext(ctx, `INSERT INTO runs(`+runCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Repo, r.Kind, r.Name, r.Tree, r.Commit, r.Ref, r.Platform, r.Status, r.Runner, r.ReusedFrom,
		r.ArtifactSHA, r.Detail, r.CreatedAt, r.StartedAt, r.FinishedAt, r.PipelineID, string(steps), string(r.Report))
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SetRunReport stores the JUnit summary of a run.
func (s *Store) SetRunReport(ctx context.Context, id string, report []byte) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET report = ? WHERE id = ?`, string(report), id)
	return err
}

// RunsByPipeline lists the runs of a pipeline in creation order.
func (s *Store) RunsByPipeline(ctx context.Context, pipelineID string) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs WHERE pipeline_id = ? ORDER BY created_at, rowid`, pipelineID)
}

// RunsSince lists runs created at or after since (RFC3339), optionally for one repo.
func (s *Store) RunsSince(ctx context.Context, repo, since string) ([]Run, error) {
	if repo == "" {
		return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs WHERE created_at >= ? ORDER BY created_at`, since)
	}
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs WHERE repo = ? AND created_at >= ? ORDER BY created_at`, repo, since)
}

func (s *Store) queryRuns(ctx context.Context, q string, args ...any) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const pipeCols = `id, repo, ref, commit_sha, tree, before_sha, trigger, actor, message, author, status, mirrors, created_at, finished_at, cancel_requested`

func scanPipeline(sc interface{ Scan(...any) error }) (Pipeline, error) {
	var p Pipeline
	var mirrors string
	err := sc.Scan(&p.ID, &p.Repo, &p.Ref, &p.Commit, &p.Tree, &p.Before, &p.Trigger, &p.Actor, &p.Message, &p.Author,
		&p.Status, &mirrors, &p.CreatedAt, &p.FinishedAt, &p.CancelRequested)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	_ = json.Unmarshal([]byte(mirrors), &p.Mirrors)
	if p.Mirrors == nil {
		p.Mirrors = []MirrorResult{}
	}
	return p, err
}

// InsertPipeline stores a new pipeline, filling ID and CreatedAt when empty.
func (s *Store) InsertPipeline(ctx context.Context, p *Pipeline) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.CreatedAt == "" {
		p.CreatedAt = now()
	}
	if p.Mirrors == nil {
		p.Mirrors = []MirrorResult{}
	}
	m, _ := json.Marshal(p.Mirrors)
	_, err := s.db.ExecContext(ctx, `INSERT INTO pipelines(`+pipeCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Repo, p.Ref, p.Commit, p.Tree, p.Before, p.Trigger, p.Actor, p.Message, p.Author, p.Status, string(m), p.CreatedAt, p.FinishedAt, p.CancelRequested)
	return err
}

// StartPipeline moves a queued pipeline to running. It reports false when the
// pipeline is no longer queued (canceled before a worker picked it up).
func (s *Store) StartPipeline(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE pipelines SET status = ? WHERE id = ? AND status = ?`, StatusRunning, id, StatusQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// CancelQueuedPipeline finishes a pipeline that is still waiting in the queue as canceled.
func (s *Store) CancelQueuedPipeline(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE pipelines SET status = ?, finished_at = ? WHERE id = ? AND status = ?`,
		StatusCanceled, now(), id, StatusQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RequestCancel flags an active pipeline for cancellation (polled by devices).
// It reports false when the pipeline is already finished.
func (s *Store) RequestCancel(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE pipelines SET cancel_requested = 1 WHERE id = ? AND status IN (?, ?)`,
		id, StatusQueued, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishPipeline records the final status and mirror results.
func (s *Store) FinishPipeline(ctx context.Context, id, status string, mirrors []MirrorResult) error {
	if mirrors == nil {
		mirrors = []MirrorResult{}
	}
	m, _ := json.Marshal(mirrors)
	_, err := s.db.ExecContext(ctx, `UPDATE pipelines SET status = ?, mirrors = ?, finished_at = ? WHERE id = ?`, status, string(m), now(), id)
	return err
}

// GetPipeline loads a pipeline by id.
func (s *Store) GetPipeline(ctx context.Context, id string) (Pipeline, error) {
	return scanPipeline(s.db.QueryRowContext(ctx, `SELECT `+pipeCols+` FROM pipelines WHERE id = ?`, id))
}

// ListPipelines returns recent pipelines, optionally filtered by repo and status.
func (s *Store) ListPipelines(ctx context.Context, repo, status string, limit int) ([]Pipeline, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + pipeCols + ` FROM pipelines WHERE 1=1`
	args := []any{}
	if repo != "" {
		q += ` AND repo = ?`
		args = append(args, repo)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC, rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pipeline{}
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StartRun marks a run as running.
func (s *Store) StartRun(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, started_at = ? WHERE id = ?`, StatusRunning, now(), id)
	return err
}

// CompleteRun records the final outcome of a run reported as running by a device.
// It reports false when the run is not running anymore.
func (s *Store) CompleteRun(ctx context.Context, r Run) (bool, error) {
	if len(r.Detail) > 2000 {
		r.Detail = r.Detail[:2000]
	}
	steps, _ := json.Marshal(nonNil(r.StepNames))
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, artifact_sha = ?, detail = ?, finished_at = ?, step_names = ?, report = ?
WHERE id = ? AND status = ?`, r.Status, r.ArtifactSHA, r.Detail, r.FinishedAt, string(steps), string(r.Report), r.ID, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishRun records the outcome of a run.
func (s *Store) FinishRun(ctx context.Context, id, status, artifactSHA, detail string) error {
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, artifact_sha = ?, detail = ?, finished_at = ? WHERE id = ?`,
		status, artifactSHA, detail, now(), id)
	return err
}

// GetRun loads a run by id.
func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs WHERE id = ?`, id))
}

// Attestation returns the newest successful original (non-reused) run for the key.
func (s *Store) Attestation(ctx context.Context, repo, kind, name, tree string) (Run, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs
WHERE repo = ? AND kind = ? AND name = ? AND tree = ? AND status = ? AND reused_from = ''
ORDER BY finished_at DESC LIMIT 1`, repo, kind, name, tree, StatusSuccess))
}

// Attestations lists the successful original runs for the key, newest first.
func (s *Store) Attestations(ctx context.Context, repo, kind, name, tree string, limit int) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs
WHERE repo = ? AND kind = ? AND name = ? AND tree = ? AND status = ? AND reused_from = ''
ORDER BY finished_at DESC LIMIT ?`, repo, kind, name, tree, StatusSuccess, limit)
}

// LatestDeviceRun returns the newest run of the key executed by a paired device.
func (s *Store) LatestDeviceRun(ctx context.Context, repo, kind, name, tree string) (Run, error) {
	return scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs
WHERE repo = ? AND kind = ? AND name = ? AND tree = ? AND runner LIKE 'device:%' AND reused_from = ''
ORDER BY created_at DESC, rowid DESC LIMIT 1`, repo, kind, name, tree))
}

// AllRuns lists every run, oldest first (garbage collection).
func (s *Store) AllRuns(ctx context.Context) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runCols+` FROM runs ORDER BY created_at, rowid`)
}

// ListRuns returns the most recent runs, optionally for one repo.
func (s *Store) ListRuns(ctx context.Context, repo string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT ` + runCols + ` FROM runs`
	args := []any{}
	if repo != "" {
		q += ` WHERE repo = ?`
		args = append(args, repo)
	}
	q += ` ORDER BY created_at DESC, rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FailInterrupted marks queued/running runs and pipelines from a previous process as failed.
func (s *Store) FailInterrupted(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET status = ?, detail = 'interrompido por reinício do servidor', finished_at = ?
WHERE status IN (?, ?)`, StatusFailed, now(), StatusQueued, StatusRunning)
	if err != nil {
		return 0, fmt.Errorf("fail interrupted: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE pipelines SET status = ?, finished_at = ? WHERE status IN (?, ?)`,
		StatusFailed, now(), StatusQueued, StatusRunning); err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DevicesActivity returns, per runner label, the platforms it reported and its last run.
func (s *Store) DevicesActivity(ctx context.Context) (map[string][]string, map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT runner, platform, MAX(created_at) FROM runs
WHERE reused_from = '' AND platform != '' GROUP BY runner, platform`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	plats, last := map[string][]string{}, map[string]string{}
	for rows.Next() {
		var runner, plat, at string
		if err := rows.Scan(&runner, &plat, &at); err != nil {
			return nil, nil, err
		}
		plats[runner] = append(plats[runner], plat)
		if at > last[runner] {
			last[runner] = at
		}
	}
	return plats, last, rows.Err()
}
