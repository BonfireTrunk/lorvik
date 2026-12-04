//go:build integration

package lorvikd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BonfireTrunk/lorvik/internal/domain"
	"github.com/BonfireTrunk/lorvik/internal/query"
	"github.com/BonfireTrunk/lorvik/internal/server"
	"github.com/BonfireTrunk/lorvik/internal/store"
)

// These tests run the service over real Postgres with two requests at the same
// moment. A hook stops the first request at a named point inside its
// transaction; the test then starts the second request and waits until it is
// either finished or queued on a row lock, and only then lets the first one go
// on. Nothing depends on a sleep: the wait ends on the database's own report.

const (
	defaultTestDatabaseURL = "postgres://lorvik:lorvik@localhost:5432/lorvik_test?sslmode=disable"
	testDeadline           = 60 * time.Second
)

var (
	// appName is the application name of this process's connections, so a
	// lock wait of another run on the same server is never taken for ours.
	appName   = fmt.Sprintf("lorvikd_races_%d", os.Getpid())
	testStore *store.Store
	probe     *pgxpool.Pool
	gen       *domain.IDGen
	skip      string
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	url, explicit := os.LookupEnv("LORVIK_TEST_DATABASE_URL")
	if url == "" {
		url, explicit = defaultTestDatabaseURL, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The name and the pool size are set on the parsed configuration, so they
	// hold whatever the URL or keyword string says.
	st, err := store.OpenWith(ctx, url, func(c *pgxpool.Config) {
		c.ConnConfig.RuntimeParams["application_name"] = appName
		c.MaxConns = max(c.MaxConns, 16)
	})
	if err != nil {
		if explicit {
			fmt.Fprintf(os.Stderr, "open LORVIK_TEST_DATABASE_URL: %v\n", err)
			return 1
		}
		skip = fmt.Sprintf("test database unavailable: %v", err)
		return m.Run()
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "migrate test database: %v\n", err)
		return 1
	}
	pcfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse probe config: %v\n", err)
		return 1
	}
	pcfg.ConnConfig.RuntimeParams["application_name"] = appName + "_probe"
	pcfg.MaxConns = max(pcfg.MaxConns, 2)
	if probe, err = pgxpool.NewWithConfig(ctx, pcfg); err != nil {
		fmt.Fprintf(os.Stderr, "open probe: %v\n", err)
		return 1
	}
	defer probe.Close()
	if gen, err = domain.NewIDGen(-1, nil); err != nil {
		fmt.Fprintf(os.Stderr, "id generator: %v\n", err)
		return 1
	}
	testStore = st
	return m.Run()
}

// gate stops the first transaction that reaches a hook point until released.
type gate struct {
	reached chan struct{}
	release chan struct{}
}

type hooks struct {
	mu    sync.Mutex
	gates map[string]*gate
	// fail reports a gate that was never released; it runs on a request's
	// goroutine, so it must not stop the test.
	fail func(msg string)
}

// arm makes the next call that reaches point wait.
func (h *hooks) arm(point string) *gate {
	g := &gate{reached: make(chan struct{}), release: make(chan struct{})}
	h.mu.Lock()
	h.gates[point] = g
	h.mu.Unlock()
	return g
}

func (h *hooks) pause(point string) {
	h.mu.Lock()
	g := h.gates[point]
	delete(h.gates, point)
	h.mu.Unlock()
	if g == nil {
		return
	}
	close(g.reached)
	select {
	case <-g.release:
	case <-time.After(testDeadline):
		h.fail("a request waited at hook point " + point + " and was never released")
	}
}

// hookStore is the store of a transaction with the hook points of the tests.
type hookStore struct {
	server.Store
	h *hooks
}

func (s hookStore) WithTx(ctx context.Context, fn func(tx server.Store) error) error {
	return s.Store.WithTx(ctx, func(tx server.Store) error { return fn(hookStore{tx, s.h}) })
}

func (s hookStore) WithSnapshot(ctx context.Context, fn func(tx server.Store) error) error {
	return s.Store.WithSnapshot(ctx, func(tx server.Store) error { return fn(hookStore{tx, s.h}) })
}

func (s hookStore) GetClaim(ctx context.Context, id domain.ID) (domain.Claim, error) {
	c, err := s.Store.GetClaim(ctx, id)
	s.h.pause("GetClaim.after")
	return c, err
}

func (s hookStore) ListChildren(ctx context.Context, id domain.ID) ([]domain.Card, error) {
	cs, err := s.Store.ListChildren(ctx, id)
	s.h.pause("ListChildren.after")
	return cs, err
}

func (s hookStore) ListBlockers(ctx context.Context, id domain.ID) ([]domain.Card, error) {
	cs, err := s.Store.ListBlockers(ctx, id)
	s.h.pause("ListBlockers.after")
	return cs, err
}

func (s hookStore) AddCardLink(ctx context.Context, l domain.CardLink) error {
	s.h.pause("AddCardLink.before")
	return s.Store.AddCardLink(ctx, l)
}

func (s hookStore) AddComment(ctx context.Context, c domain.Comment) error {
	err := s.Store.AddComment(ctx, c)
	s.h.pause("AddComment.after")
	return err
}

func (s hookStore) UpdateProject(ctx context.Context, p domain.Project) (domain.Project, error) {
	s.h.pause("UpdateProject.before")
	return s.Store.UpdateProject(ctx, p)
}

func (s hookStore) ListCards(ctx context.Context, projectID domain.ID, f query.CardFilter) ([]domain.Card, int, error) {
	cs, n, err := s.Store.ListCards(ctx, projectID, f)
	s.h.pause("ListCards.after")
	return cs, n, err
}

func (s hookStore) LockCard(ctx context.Context, id domain.ID) (domain.Card, error) {
	c, err := s.Store.LockCard(ctx, id)
	s.h.pause("LockCard.after:" + id.String())
	return c, err
}

func (s hookStore) GetCardByNumber(ctx context.Context, projectID domain.ID, number int64) (domain.Card, error) {
	c, err := s.Store.GetCardByNumber(ctx, projectID, number)
	s.h.pause("GetCardByNumber.after")
	return c, err
}

func (s hookStore) CreateCard(ctx context.Context, c domain.Card) (domain.Card, error) {
	s.h.pause("CreateCard.before")
	return s.Store.CreateCard(ctx, c)
}

func (s hookStore) GetNotePage(ctx context.Context, id domain.ID) (string, error) {
	s.h.pause("GetNotePage.before")
	return s.Store.GetNotePage(ctx, id)
}

func (s hookStore) UpdateUser(ctx context.Context, u domain.User) (domain.User, error) {
	s.h.pause("UpdateUser.before")
	return s.Store.UpdateUser(ctx, u)
}

func (s hookStore) GetCardPage(ctx context.Context, id domain.ID) (string, error) {
	s.h.pause("GetCardPage.before")
	return s.Store.GetCardPage(ctx, id)
}

func (s hookStore) GetLock(ctx context.Context, orgID domain.ID, name string) (domain.Lock, error) {
	l, err := s.Store.GetLock(ctx, orgID, name)
	s.h.pause("GetLock.after")
	return l, err
}

// harness is one org with two owners and a project, served by a Service over
// the hooked store.
type harness struct {
	t     *testing.T
	svc   *server.Service
	hooks *hooks
	org   domain.Org
	proj  domain.Project
	alice server.Principal
	bob   server.Principal
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	if testStore == nil {
		t.Skip(skip)
	}
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	org, err := testStore.CreateOrg(ctx, domain.Org{ID: gen.New(), Name: "Races", Status: domain.RecordActive, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create org: %v", err)
	}
	owner := func(login string) server.Principal {
		u, err := testStore.CreateUser(ctx, domain.User{ID: gen.New(), Login: login + gen.New().String(), Name: login, Status: domain.RecordActive, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return server.Principal{Actor: u.Ref(), OrgID: org.ID, OrgRole: domain.RoleOwner, HasOrgRole: true, Scope: domain.ScopeWrite}
	}
	h := &harness{t: t, hooks: &hooks{gates: map[string]*gate{}, fail: func(msg string) { t.Error(msg) }}, org: org, alice: owner("alice"), bob: owner("bob")}
	h.proj, err = testStore.CreateProject(ctx, domain.Project{ID: gen.New(), OrgID: org.ID, Slug: "main", Name: "main", Visibility: domain.VisibilityOrg,
		Concurrency: domain.ConcurrencyParallel, Scope: domain.ProjectScopeProject, Lease: 30 * time.Minute, CreatedBy: h.alice.Actor,
		Status: domain.RecordActive, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	h.svc = server.NewService(hookStore{serverStore{testStore}, h.hooks}, gen, nil, slog.New(slog.DiscardHandler))
	return h
}

func (h *harness) as(p server.Principal) context.Context {
	ctx, cancel := context.WithTimeout(server.WithPrincipal(context.Background(), p), testDeadline)
	h.t.Cleanup(cancel)
	return ctx
}

// job is a request running in the background.
type job struct {
	done chan struct{}
	err  error
}

func (h *harness) async(f func() error) *job {
	j := &job{done: make(chan struct{})}
	go func() {
		defer close(j.done)
		j.err = f()
	}()
	return j
}

func (j *job) finished() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// reach waits until a request stops at the gate.
func (h *harness) reach(g *gate) {
	h.t.Helper()
	select {
	case <-g.reached:
	case <-time.After(testDeadline):
		h.t.Fatal("no request reached the hook point")
	}
}

// settle waits until j has finished or a backend of the tests waits on a row
// lock, and reports which: true means j is queued behind the stopped request.
func (h *harness) settle(j *job) (queued bool) {
	h.t.Helper()
	deadline := time.Now().Add(testDeadline)
	for time.Now().Before(deadline) {
		if j.finished() {
			return false
		}
		// A backend of this run that waits on a lock held by another backend of
		// this run: the second request queued behind the stopped first one.
		var n int
		err := probe.QueryRow(h.t.Context(), `SELECT count(*) FROM pg_stat_activity w
			WHERE w.datname = current_database() AND w.application_name = $1 AND w.wait_event_type = 'Lock'
			  AND EXISTS (SELECT 1 FROM unnest(pg_blocking_pids(w.pid)) b
			              JOIN pg_stat_activity h ON h.pid = b AND h.application_name = $1)`, appName).Scan(&n)
		if err != nil {
			h.t.Fatalf("poll pg_stat_activity: %v", err)
		}
		if n > 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("the second request neither finished nor queued")
	return false
}

// wait joins j and returns its error.
func (h *harness) wait(j *job) error {
	h.t.Helper()
	select {
	case <-j.done:
		return j.err
	case <-time.After(testDeadline):
		h.t.Fatal("request did not finish")
		return nil
	}
}
