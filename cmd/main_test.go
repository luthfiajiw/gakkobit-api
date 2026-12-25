package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"nihon-no-hikari-api/internal/auth"
	"nihon-no-hikari-api/internal/course"
	"nihon-no-hikari-api/internal/course/model"
	"nihon-no-hikari-api/internal/kotoba"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/internal/reading"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type routeAuth struct{}

func (routeAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.SendStatus(401)
		}
		return c.Next()
	}
}

func (routeAuth) RequireRole(role string) fiber.Handler {
	if role != "Admin" {
		panic("unexpected administrative role")
	}
	return func(c fiber.Ctx) error {
		if c.Get("Authorization") != "Bearer Admin" {
			return c.SendStatus(403)
		}
		return c.Next()
	}
}

func (routeAuth) InvalidateSession(uuid.UUID) {}
func (routeAuth) InvalidateUser(uuid.UUID)    {}

type aiRouteAuth struct{ routeAuth }

func (m aiRouteAuth) AuthMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Locals(utils.UserIDKey, uuid.New())
		return m.routeAuth.AuthMiddleware()(c)
	}
}

func TestAdminAIGenerationRoutes(t *testing.T) {
	app := fiber.New()
	auth := aiRouteAuth{}
	question.NewHandler(nil, auth).RegisterRoutes(app)
	kotoba.NewHandler(nil, auth).RegisterRoutes(app)
	reading.NewHandler(nil, auth).RegisterRoutes(app)
	for _, path := range []string{"question-sets", "kotoba", "readings"} {
		for _, test := range []struct {
			token string
			want  int
		}{{"", 401}, {"Bearer User", 403}, {"Bearer Admin", 503}} {
			req := httptest.NewRequest("POST", "/api/v1/admin/"+path+"/ai/generate", strings.NewReader("{}"))
			req.Header.Set("Authorization", test.token)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != test.want {
				t.Errorf("%s %q: got %d, want %d", path, test.token, resp.StatusCode, test.want)
			}
		}
	}
}

type courseRoutesService struct{ course.Service }

func (courseRoutesService) ListAdminContent(_ context.Context, kind string) (model.ContentListResponse, error) {
	return model.ContentListResponse{Success: true, Data: []json.RawMessage{json.RawMessage(`{"kind":"` + kind + `"}`)}}, nil
}

func (courseRoutesService) ListAdminContentPaginated(_ context.Context, kind string, _ model.AdminListFilter) (model.ContentListResponse, error) {
	return model.ContentListResponse{Success: true, Data: []json.RawMessage{json.RawMessage(`{"kind":"` + kind + `"}`)}}, nil
}

func (courseRoutesService) AdminLevels(context.Context) (model.LevelsResponse, error) {
	return model.LevelsResponse{Success: true, Data: []model.Level{}}, nil
}

func (courseRoutesService) AdminLevelsPaginated(context.Context, model.AdminListFilter) (model.LevelsResponse, error) {
	return model.LevelsResponse{Success: true, Data: []model.Level{}}, nil
}

type questionRoutesService struct{ question.Service }

func (questionRoutesService) ListAdminQuestionSets(context.Context) (question.ContentListResponse, error) {
	return question.ContentListResponse{Success: true, Data: []json.RawMessage{}}, nil
}

func (questionRoutesService) ListAdminQuestionSetsPaginated(context.Context, question.QuestionSetFilter) (question.ContentListResponse, error) {
	return question.ContentListResponse{Success: true, Data: []json.RawMessage{}}, nil
}

func (questionRoutesService) Templates(context.Context) (question.TemplatesResponse, error) {
	return question.TemplatesResponse{Success: true, Data: []question.StrokeTemplate{}}, nil
}

func (questionRoutesService) TemplatesPaginated(context.Context, question.TemplateFilter) (question.TemplatesResponse, error) {
	return question.TemplatesResponse{Success: true, Data: []question.StrokeTemplate{}}, nil
}

func domainRoutes() *fiber.App {
	app := fiber.New()
	m := routeAuth{}
	auth.NewHandler(nil, utils.BodyValidator{}, m).RegisterRoutes(app)
	course.NewHandler(courseRoutesService{course.NewService(nil, nil, nil)}, m).RegisterRoutes(app)
	question.NewHandler(questionRoutesService{question.NewService(nil, nil)}, m).RegisterRoutes(app)
	return app
}

func TestAdminResourceRoutes(t *testing.T) {
	app := domainRoutes()
	routes := []struct {
		method, path string
		adminStatus  int
	}{
		{"GET", "/admin/me", 200},
		{"GET", "/admin/catalog?course_id=bad", 400},
		{"GET", "/admin/levels", 200},
		{"POST", "/admin/levels", 400},
		{"GET", "/admin/levels/bad", 400},
		{"DELETE", "/admin/levels/bad", 400},
		{"POST", "/admin/lessons/preview", 200},
		{"POST", "/admin/modules/reorder", 400},
		{"POST", "/admin/lessons/reorder", 400},
		{"GET", "/admin/templates", 200},
		{"GET", "/admin/templates/bad", 400},
		{"POST", "/admin/templates/preview", 400},
		{"POST", "/admin/templates", 400},
		{"PATCH", "/admin/templates/bad", 400},
	}
	for _, resource := range []string{"courses", "modules", "lessons", "question-sets"} {
		base := "/admin/" + resource
		routes = append(routes, []struct {
			method, path string
			adminStatus  int
		}{
			{"GET", base, 200}, {"POST", base, 400},
			{"GET", base + "/bad", 400}, {"PATCH", base + "/bad", 400},
			{"DELETE", base + "/bad", 400}, {"POST", base + "/bad/publish", 400},
			{"POST", base + "/bad/restore", 400},
		}...)
	}
	for _, route := range routes {
		for _, access := range []struct {
			header string
			status int
		}{{"", 401}, {"Bearer Student", 403}, {"Bearer Admin", route.adminStatus}} {
			t.Run(route.method+route.path+access.header, func(t *testing.T) {
				req := httptest.NewRequest(route.method, "/api/v1"+route.path, strings.NewReader(`{}`))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", access.header)
				res, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				if res.StatusCode != access.status {
					t.Fatalf("got %d; want %d", res.StatusCode, access.status)
				}
			})
		}
	}
}

func TestLegacyAdminContentRoutesAreRemoved(t *testing.T) {
	app := domainRoutes()
	for _, kind := range []string{"course", "module", "lesson", "question_set", "unknown"} {
		for _, route := range []struct{ method, suffix string }{
			{"GET", ""}, {"POST", ""}, {"POST", "/reorder"},
			{"GET", "/" + uuid.NewString()}, {"PATCH", "/" + uuid.NewString()},
			{"DELETE", "/" + uuid.NewString()}, {"POST", "/" + uuid.NewString() + "/publish"},
			{"POST", "/" + uuid.NewString() + "/restore"},
		} {
			req := httptest.NewRequest(route.method, "/api/v1/admin/content/"+kind+route.suffix, nil)
			req.Header.Set("Authorization", "Bearer Admin")
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 404 {
				t.Fatalf("legacy route still available: %s %s (%d)", route.method, req.URL.Path, res.StatusCode)
			}
		}
	}
	req := httptest.NewRequest("POST", "/api/v1/admin/lesson-content/preview", nil)
	req.Header.Set("Authorization", "Bearer Admin")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("legacy lesson preview returned %d", res.StatusCode)
	}
}

type pipeListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		ch:     make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	clientConn, serverConn := net.Pipe()
	select {
	case l.ch <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}

func TestRunServerGracefulShutdownOrderAndInFlightRequest(t *testing.T) {
	app := fiber.New(fiber.Config{
		ReadTimeout: 5 * time.Second,
		IdleTimeout: 5 * time.Second,
	})

	reqStarted := make(chan struct{})
	releaseReq := make(chan struct{})
	app.Get("/slow", func(c fiber.Ctx) error {
		close(reqStarted)
		<-releaseReq
		return c.SendString("done")
	})

	ln := newPipeListener()

	var (
		mu     sync.Mutex
		events []string
	)
	record := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- runServer(ctx, serverLifecycle{
			shutdownTimeout: 3 * time.Second,
			start: func() error {
				return app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true})
			},
			shutdown: func(sctx context.Context) error {
				err := app.ShutdownWithContext(sctx)
				record("http_shutdown")
				return err
			},
			runWorkers: []func(context.Context){
				func(wctx context.Context) {
					<-wctx.Done()
					record("worker_stopped")
				},
			},
			closeDB: func() {
				record("db_closed")
			},
		})
	}()

	type httpResult struct {
		status int
		body   string
		err    error
	}
	respCh := make(chan httpResult, 1)
	go func() {
		client := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				DialContext: ln.DialContext,
			},
		}
		res, err := client.Get("http://in-memory.test/slow")
		if err != nil {
			respCh <- httpResult{err: err}
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		respCh <- httpResult{status: res.StatusCode, body: string(b), err: err}
	}()

	select {
	case <-reqStarted:
	case res := <-respCh:
		t.Fatalf("request finished before handler started: status=%d body=%q err=%v", res.status, res.body, res.err)
	case err := <-runErrCh:
		t.Fatalf("runServer exited before request started: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight request to start")
	}

	// Trigger graceful shutdown while the HTTP request is still in-flight.
	cancel()

	// Allow the in-flight request to complete slightly after shutdown starts.
	time.Sleep(50 * time.Millisecond)
	close(releaseReq)

	select {
	case res := <-respCh:
		if res.err != nil {
			t.Fatalf("in-flight request failed: %v", res.err)
		}
		if res.status != http.StatusOK || res.body != "done" {
			t.Fatalf("unexpected in-flight response: status=%d body=%q", res.status, res.body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for in-flight HTTP response")
	}

	select {
	case err := <-runErrCh:
		if err != nil {
			t.Fatalf("runServer returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runServer to finish")
	}

	wantOrder := []string{"http_shutdown", "worker_stopped", "db_closed"}
	mu.Lock()
	gotOrder := append([]string(nil), events...)
	mu.Unlock()
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("shutdown order = %v; want %v", gotOrder, wantOrder)
	}
}

func TestRunServerShutdownTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverStopped := make(chan struct{})
	workerRelease := make(chan struct{})
	defer close(workerRelease)

	var dbClosed bool
	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- runServer(ctx, serverLifecycle{
			shutdownTimeout: 50 * time.Millisecond,
			start: func() error {
				<-serverStopped
				return nil
			},
			shutdown: func(context.Context) error {
				close(serverStopped)
				return nil
			},
			runWorkers: []func(context.Context){
				func(context.Context) {
					// Simulate a stuck worker that ignores context cancellation.
					<-workerRelease
				},
			},
			closeDB: func() {
				dbClosed = true
			},
		})
	}()

	cancel()

	select {
	case err := <-runErrCh:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runServer hung instead of respecting shutdown timeout")
	}

	if !dbClosed {
		t.Fatal("expected closeDB to be called even on shutdown timeout")
	}
}

func TestRunServerStartupErrorCleansUpResources(t *testing.T) {
	wantErr := errors.New("address already in use")
	var (
		mu     sync.Mutex
		events []string
	)
	record := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}

	err := runServer(context.Background(), serverLifecycle{
		shutdownTimeout: time.Second,
		start: func() error {
			return wantErr
		},
		runWorkers: []func(context.Context){
			func(wctx context.Context) {
				<-wctx.Done()
				record("worker_stopped")
			},
		},
		closeDB: func() {
			record("db_closed")
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}

	wantOrder := []string{"worker_stopped", "db_closed"}
	mu.Lock()
	gotOrder := append([]string(nil), events...)
	mu.Unlock()
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("cleanup order = %v; want %v", gotOrder, wantOrder)
	}
}

func TestRunServerStopsMultipleWorkersBeforeClosingDB(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverStopped := make(chan struct{})
	var (
		mu             sync.Mutex
		workersStopped int
		dbClosedAfter  int
	)

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- runServer(ctx, serverLifecycle{
			shutdownTimeout: 2 * time.Second,
			start: func() error {
				<-serverStopped
				return nil
			},
			shutdown: func(context.Context) error {
				close(serverStopped)
				return nil
			},
			runWorkers: []func(context.Context){
				func(wctx context.Context) {
					<-wctx.Done()
					mu.Lock()
					workersStopped++
					mu.Unlock()
				},
				func(wctx context.Context) {
					<-wctx.Done()
					time.Sleep(20 * time.Millisecond)
					mu.Lock()
					workersStopped++
					mu.Unlock()
				},
			},
			closeDB: func() {
				mu.Lock()
				dbClosedAfter = workersStopped
				mu.Unlock()
			},
		})
	}()

	cancel()
	select {
	case err := <-runErrCh:
		if err != nil {
			t.Fatalf("runServer() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runServer timed out")
	}
	if dbClosedAfter != 2 {
		t.Fatalf("expected both workers stopped before closeDB, got %d", dbClosedAfter)
	}
}

func TestRunServerRecoversWorkerPanic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverStopped := make(chan struct{})
	restarted := make(chan struct{})
	var runs int
	var mu sync.Mutex

	runErrCh := make(chan error, 1)
	go func() {
		runErrCh <- runServer(ctx, serverLifecycle{
			shutdownTimeout:   2 * time.Second,
			workerRestartWait: 10 * time.Millisecond,
			start: func() error {
				<-serverStopped
				return nil
			},
			shutdown: func(context.Context) error {
				close(serverStopped)
				return nil
			},
			runWorkers: []func(context.Context){
				func(wctx context.Context) {
					mu.Lock()
					runs++
					attempt := runs
					mu.Unlock()
					if attempt == 1 {
						panic("simulated worker crash")
					}
					close(restarted)
					<-wctx.Done()
				},
			},
		})
	}()

	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("panicking worker was not recovered and restarted")
	}

	cancel()
	select {
	case err := <-runErrCh:
		if err != nil {
			t.Fatalf("runServer() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runServer timed out after worker panic recovery")
	}
}
