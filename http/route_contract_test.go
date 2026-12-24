package http

import (
	"io"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lejianwen/rustdesk-api/v2/internal/app"
	"github.com/lejianwen/rustdesk-api/v2/service"
	"github.com/sirupsen/logrus"
	"github.com/swaggo/swag"
)

// Use the same two source sets as the release build. Checking only route
// counts would miss a changed method, spelling, parameter name or prefix.
func TestRouteContracts(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(".."); err != nil {
		t.Fatal(err)
	}
	rt := &app.Runtime{Logger: logrus.New(), Validator: app.NewValidator("en")}
	rt.Localizer = app.NewLocalizer("resources", "en")
	rt.Services = service.New(&rt.Config, nil, rt.Logger, nil, nil)
	mode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() {
		gin.SetMode(mode)
		if err := os.Chdir(dir); err != nil {
			t.Error(err)
		}
	})
	rt.Config.Gin.Mode = gin.TestMode
	rt.Config.Gin.TrustProxy = ""
	resources := t.TempDir()
	rt.Config.Gin.ResourcesPath = resources
	for _, name := range []string{"admin", "web", "web2"} {
		if err := os.Mkdir(filepath.Join(resources, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(resources, name, "index.html"), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	expected := map[string]bool{}
	for _, doc := range []struct {
		exclude string
		count   int
	}{{"admin", 35}, {"api", 113}} {
		parser := swag.New(swag.SetExcludedDirsAndFiles("http/controller/"+doc.exclude), swag.SetDebugger(log.New(io.Discard, "", 0)), swag.SetStrict(true))
		if err := parser.ParseAPI(".", "cmd/apimain.go", 0); err != nil {
			t.Fatal(err)
		}
		spec := parser.GetSwagger()
		before := len(expected)
		for path, op := range spec.Paths.Paths {
			for method, present := range map[string]bool{"GET": op.Get != nil, "POST": op.Post != nil, "PUT": op.Put != nil, "DELETE": op.Delete != nil, "PATCH": op.Patch != nil} {
				if present {
					key := method + " " + spec.BasePath + path
					if expected[key] {
						t.Fatalf("duplicate operation %s", key)
					}
					expected[key] = true
				}
			}
		}
		if n := len(expected) - before; n != doc.count {
			t.Errorf("excluding %s: %d operations, want %d", doc.exclude, n, doc.count)
		}
	}
	param := regexp.MustCompile(`:(\w+)`)
	for _, flags := range [][2]int{{0, 0}, {0, 1}, {1, 0}, {1, 1}} {
		enabled, swagger := flags[0], flags[1]
		rt.Config.App.WebClient = enabled
		rt.Config.App.ShowSwagger = swagger
		actual := map[string]bool{}
		handler := newRouter(rt)
		for _, r := range handler.Routes() {
			key := r.Method + " " + param.ReplaceAllString(r.Path, "{$1}")
			actual[key] = true
			if strings.HasPrefix(r.Path, "/api/") && !expected[key] {
				t.Errorf("undocumented %s", key)
			}
		}
		optional := map[string]bool{"POST /api/shared-peer": true, "POST /api/server-config": true, "POST /api/server-config-v2": true}
		for key := range expected {
			if actual[key] != (enabled == 1 || !optional[key]) {
				t.Errorf("web=%d: unexpected registration for %s", enabled, key)
			}
		}
		for _, key := range []string{"GET /", "GET /_admin/*filepath", "GET /upload/*filepath"} {
			if !actual[key] {
				t.Errorf("missing %s", key)
			}
		}
		for _, key := range []string{"GET /webclient/*filepath", "GET /webclient2/*filepath", "GET /webclient-config/index.js"} {
			if actual[key] != (enabled == 1) {
				t.Errorf("web=%d: unexpected registration for %s", enabled, key)
			}
		}
		for _, key := range []string{"GET /swagger/*any", "GET /admin/swagger/*any"} {
			if actual[key] != (swagger == 1) {
				t.Errorf("swagger=%d: unexpected registration for %s", swagger, key)
			}
		}
		get := func(path string, expected int) *httptest.ResponseRecorder {
			t.Helper()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
			if rec.Code != expected {
				t.Errorf("%s flags %v returned %d, want %d", path, flags, rec.Code, expected)
			}
			return rec
		}
		for _, path := range []string{"/api/oauth/callback", "/api/oauth/login", "/api/oauth/msg", "/api/oidc/login", "/api/user/info", "/api/currentUser"} {
			get(path, 404)
		}
		if !strings.Contains(get("/api/oidc/callback", 200).Body.String(), "/api/oidc/msg") {
			t.Error("callback page is missing the localization script")
		}
		msg := get("/api/oidc/msg?lang=en&msg=OauthSuccess", 200)
		if !strings.HasPrefix(msg.Header().Get("Content-Type"), "application/javascript") || !strings.Contains(msg.Body.String(), "msg = ") {
			t.Error("callback localization did not return the message script")
		}
		if get("/", 302).Header().Get("Location") != "/_admin/" || get("/_admin/", 200).Body.String() != "admin" {
			t.Error("admin entry point")
		}
		for _, path := range []string{"/webclient/", "/webclient2/", "/webclient-config/index.js"} {
			if enabled == 1 {
				get(path, 200)
			} else {
				get(path, 404)
			}
		}
		for _, prefix := range []string{"/swagger/", "/admin/swagger/"} {
			if swagger == 1 {
				get(prefix+"index.html", 200)
				get(prefix+"doc.json", 200)
			} else {
				get(prefix+"index.html", 404)
			}
		}
		for _, name := range []string{"oauth_fail.html", "oauth_success.html"} {
			rec := httptest.NewRecorder()
			if err := handler.HTMLRender.Instance(name, gin.H{"message": "test"}).Render(rec); err != nil || rec.Body.Len() == 0 {
				t.Fatalf("template %s: %v", name, err)
			}
		}
	}
}
