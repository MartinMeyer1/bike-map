package services

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"bike-map/apiHandlers"
	"bike-map/config"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

// Access control tests. They drive the real PocketBase HTTP API with the
// collections, rules and hooks the app installs at startup, so they pin down
// who may do what exactly as production enforces it.
//
// Fixtures (see newTestApp): one user per role plus a second editor, a ridden
// trail and an unridden ("draft") trail both owned by the editor, a rating of
// the ridden trail by the editor, and a comment on the draft by the viewer.
//
// A rule that rejects a create answers 400; a rule that rejects an update or
// delete answers 404, because the record is filtered out of the query.

const testGPX = `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" creator="test" xmlns="http://www.topografix.com/GPX/1/1">
  <trk><trkseg>
    <trkpt lat="46.5000" lon="6.6000"><ele>500</ele></trkpt>
    <trkpt lat="46.5100" lon="6.6100"><ele>520</ele></trkpt>
  </trkseg></trk>
</gpx>`

// A valid GPX file that holds a route but no track: the tile pipeline only
// reads tracks, so a trail made from it would never appear on the map.
const routeOnlyGPX = `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" creator="test" xmlns="http://www.topografix.com/GPX/1/1">
  <rte>
    <rtept lat="46.5000" lon="6.6000"/>
    <rtept lat="46.5100" lon="6.6100"/>
  </rte>
</gpx>`

// Fixture ids. PocketBase ids are 15 lowercase alphanumerics.
const (
	viewerID        = "viewer000000001"
	editorID        = "editor000000001"
	otherEditorID   = "editor000000002"
	adminID         = "admin0000000001"
	riddenTrailID   = "ridden000000001"
	draftTrailID    = "draft0000000001"
	editorRatingID  = "rating000000001"
	viewerCommentID = "comment00000001"
)

func newAccessTestApp(t testing.TB) *tests.TestApp {
	t.Helper()
	return newTestApp(t, nil)
}

// newTestApp builds a PocketBase app with BikeMap's schema, hooks and fixtures.
// With an orchestration service, trail and engagement changes reach the tiles.
func newTestApp(t testing.TB, orchestration *OrchestrationService) *tests.TestApp {
	t.Helper()

	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setupCollections(t, app)
	NewHookManagerService(NewAuthService(&config.Config{}), orchestration).SetupAllHooks(app)

	newUser(t, app, viewerID, "Viewer")
	newUser(t, app, editorID, "Editor")
	newUser(t, app, otherEditorID, "Editor")
	newUser(t, app, adminID, "Admin")
	newTrail(t, app, riddenTrailID, editorID, true)
	newTrail(t, app, draftTrailID, editorID, false)
	newRecord(t, app, "trail_ratings", editorRatingID, map[string]any{
		"trail": riddenTrailID, "user": editorID, "rating": 4,
	})
	newRecord(t, app, "trail_comments", viewerCommentID, map[string]any{
		"trail": draftTrailID, "user": viewerID, "comment": "nice",
	})

	return app
}

// setupCollections runs the same collection setup as AppService.SetupCollections,
// minus OAuth and the admin account, which need real configuration.
func setupCollections(t testing.TB, app core.App) {
	t.Helper()
	cfg := &config.Config{}
	collections := NewCollectionService(cfg, NewAuthService(cfg))
	for _, setup := range []func(core.App) error{
		collections.EnsureTrailsCollection,
		collections.EnsureTrailRatingsCollection,
		collections.EnsureTrailCommentsCollection,
		collections.EnsureRatingAverageCollection,
		collections.ConfigureUsersCollection,
	} {
		if err := setup(app); err != nil {
			t.Fatal(err)
		}
	}
}

func newUser(t testing.TB, app core.App, id, role string) {
	t.Helper()
	users, _ := app.FindCollectionByNameOrId("users")
	u := core.NewRecord(users)
	u.Id = id
	u.SetEmail(id + "@example.com")
	u.SetPassword("password123")
	u.Set("role", role)
	if err := app.Save(u); err != nil {
		t.Fatal(err)
	}
}

func newTrail(t testing.TB, app core.App, id, owner string, ridden bool) {
	t.Helper()
	file, err := filesystem.NewFileFromBytes([]byte(testGPX), "trail.gpx")
	if err != nil {
		t.Fatal(err)
	}
	newRecord(t, app, "trails", id, map[string]any{
		"name": id, "level": "S1", "owner": owner, "ridden": ridden, "file": file,
	})
}

func newRecord(t testing.TB, app core.App, collection, id string, fields map[string]any) {
	t.Helper()
	c, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(c)
	r.Id = id
	for k, v := range fields {
		r.Set(k, v)
	}
	if err := app.Save(r); err != nil {
		t.Fatal(err)
	}
}

func authHeader(t testing.TB, app core.App, userID string) map[string]string {
	t.Helper()
	u, err := app.FindRecordById("users", userID)
	if err != nil {
		t.Fatal(err)
	}
	token, err := u.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"Authorization": token}
}

// multipartBody builds a multipart body with the given fields and, when gpx is
// not empty, a GPX file in the "file" field.
func multipartBody(fields map[string]string, gpx string) (io.Reader, map[string]string) {
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	if gpx != "" {
		part, _ := w.CreateFormFile("file", "upload.gpx")
		_, _ = part.Write([]byte(gpx))
	}
	_ = w.Close()
	return body, map[string]string{"Content-Type": w.FormDataContentType()}
}

// trailUpload builds a trail creation body, as the upload panel sends it.
func trailUpload(owner, gpx string) (io.Reader, map[string]string) {
	return multipartBody(map[string]string{"name": "New trail", "level": "S2", "owner": owner}, gpx)
}

// scenario adds the shared app factory and, once the app (and so the user)
// exists, the auth header. ApiScenario reads Headers after BeforeTestFunc.
func scenario(s tests.ApiScenario, asUser string) tests.ApiScenario {
	if s.Headers == nil {
		s.Headers = map[string]string{}
	}
	s.TestAppFactory = newAccessTestApp
	s.BeforeTestFunc = func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		if asUser != "" {
			s.Headers["Authorization"] = authHeader(t, app, asUser)["Authorization"]
		}
	}
	return s
}

// jsonRequest is a scenario sending a JSON body as asUser ("" for anonymous).
func jsonRequest(name, method, url, body, asUser string, status int) tests.ApiScenario {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	return scenario(tests.ApiScenario{
		Name:            name,
		Method:          method,
		URL:             url,
		Body:            reader,
		ExpectedStatus:  status,
		ExpectedContent: []string{""}, // any body; the status is what matters
	}, asUser)
}

// Only editors and admins may upload trails; anonymous users and viewers are
// refused.
func TestTrailCreationRequiresEditorRole(t *testing.T) {
	for _, c := range []struct {
		name   string
		asUser string
		status int
	}{
		{"anonymous", "", http.StatusBadRequest},
		// The collection rule rejects viewers before the role hook runs; the
		// hook is a second line of defence should the rule ever be loosened.
		{"viewer", viewerID, http.StatusBadRequest},
		{"editor", editorID, http.StatusOK},
		{"admin", adminID, http.StatusOK},
	} {
		owner := c.asUser
		if owner == "" {
			owner = editorID
		}
		body, headers := trailUpload(owner, testGPX)
		s := scenario(tests.ApiScenario{
			Name:            c.name,
			Method:          http.MethodPost,
			URL:             "/api/collections/trails/records",
			Body:            body,
			Headers:         headers,
			ExpectedStatus:  c.status,
			ExpectedContent: []string{""},
		}, c.asUser)
		s.Test(t)
	}
}

// Who may edit a trail: its owner and admins always; any editor while the
// trail is not yet marked as ridden; nobody else. Viewers never edit trails.
func TestTrailEditRules(t *testing.T) {
	rename := func(name, trailID, asUser string, status int) tests.ApiScenario {
		return jsonRequest(name, http.MethodPatch, "/api/collections/trails/records/"+trailID,
			`{"name":"renamed"}`, asUser, status)
	}
	for _, s := range []tests.ApiScenario{
		rename("owner edits own ridden trail", riddenTrailID, editorID, http.StatusOK),
		rename("admin edits any trail", riddenTrailID, adminID, http.StatusOK),
		rename("other editor cannot edit a ridden trail", riddenTrailID, otherEditorID, http.StatusNotFound),
		rename("viewer cannot edit a ridden trail", riddenTrailID, viewerID, http.StatusNotFound),
		rename("anonymous cannot edit an unridden trail", draftTrailID, "", http.StatusNotFound),
		// Unridden trails are proposals any editor may improve...
		rename("other editor can edit an unridden trail", draftTrailID, otherEditorID, http.StatusOK),
		// ...but not viewers.
		rename("viewer cannot edit an unridden trail", draftTrailID, viewerID, http.StatusNotFound),
	} {
		s.Test(t)
	}
}

// Who may delete a trail: the same people who may edit it.
func TestTrailDeleteRules(t *testing.T) {
	remove := func(name, trailID, asUser string, status int) tests.ApiScenario {
		return jsonRequest(name, http.MethodDelete, "/api/collections/trails/records/"+trailID,
			"", asUser, status)
	}
	for _, s := range []tests.ApiScenario{
		remove("owner deletes own trail", riddenTrailID, editorID, http.StatusNoContent),
		remove("other editor cannot delete a ridden trail", riddenTrailID, otherEditorID, http.StatusNotFound),
		remove("anonymous cannot delete", riddenTrailID, "", http.StatusNotFound),
		remove("viewer cannot delete an unridden trail", draftTrailID, viewerID, http.StatusNotFound),
		remove("other editor can delete an unridden trail", draftTrailID, otherEditorID, http.StatusNoContent),
	} {
		s.Test(t)
	}
}

// Roles are only ever granted by an admin: sign-up always yields a viewer, and
// users cannot change their own role.
func TestUsersCannotGrantThemselvesARole(t *testing.T) {
	signUp := jsonRequest("self sign-up asking for Admin gets Viewer", http.MethodPost,
		"/api/collections/users/records",
		`{"email":"new@example.com","password":"password123","passwordConfirm":"password123","role":"Admin"}`,
		"", http.StatusOK)
	signUp.ExpectedContent = []string{`"role":"Viewer"`}

	promotedByAdmin := jsonRequest("admin can promote a viewer", http.MethodPatch,
		"/api/collections/users/records/"+viewerID, `{"role":"Editor"}`, adminID, http.StatusOK)
	promotedByAdmin.ExpectedContent = []string{`"role":"Editor"`}

	for _, s := range []tests.ApiScenario{
		signUp,
		jsonRequest("viewer cannot promote themselves", http.MethodPatch,
			"/api/collections/users/records/"+viewerID, `{"role":"Editor"}`, viewerID, http.StatusForbidden),
		jsonRequest("editor cannot promote themselves to admin", http.MethodPatch,
			"/api/collections/users/records/"+editorID, `{"role":"Admin"}`, editorID, http.StatusForbidden),
		promotedByAdmin,
	} {
		s.Test(t)
	}
}

// Ratings: any signed-in user may rate once per trail and only change their
// own rating; the rating averages are written by the backend only.
func TestRatingRules(t *testing.T) {
	for _, s := range []tests.ApiScenario{
		jsonRequest("viewer can rate a trail", http.MethodPost, "/api/collections/trail_ratings/records",
			`{"trail":"`+draftTrailID+`","user":"`+viewerID+`","rating":5}`, viewerID, http.StatusOK),
		jsonRequest("anonymous cannot rate", http.MethodPost, "/api/collections/trail_ratings/records",
			`{"trail":"`+draftTrailID+`","user":"`+viewerID+`","rating":5}`, "", http.StatusBadRequest),
		jsonRequest("a user cannot rate the same trail twice", http.MethodPost, "/api/collections/trail_ratings/records",
			`{"trail":"`+riddenTrailID+`","user":"`+editorID+`","rating":2}`, editorID, http.StatusBadRequest),
		jsonRequest("a user cannot change someone else's rating", http.MethodPatch,
			"/api/collections/trail_ratings/records/"+editorRatingID, `{"rating":1}`, viewerID, http.StatusNotFound),
		jsonRequest("nobody but the system writes rating averages", http.MethodPost, "/api/collections/rating_average/records",
			`{"trail":"`+riddenTrailID+`","average":5,"count":100}`, editorID, http.StatusBadRequest),
	} {
		s.Test(t)
	}
}

// Nobody may create or reassign a trail, rating or comment under another
// user's name. A trail's owner is never set from the request body except by an
// admin; the only other way ownership changes is by confirming the trail (see
// TestConfirmingATrailTransfersOwnership).
func TestNobodyActsInSomeoneElsesName(t *testing.T) {
	trailForSomeoneElse, headers := trailUpload(otherEditorID, testGPX)

	for _, s := range []tests.ApiScenario{
		scenario(tests.ApiScenario{
			Name:            "editor cannot upload a trail owned by another user",
			Method:          http.MethodPost,
			URL:             "/api/collections/trails/records",
			Body:            trailForSomeoneElse,
			Headers:         headers,
			ExpectedStatus:  http.StatusBadRequest,
			ExpectedContent: []string{""},
		}, editorID),
		// Editing an unridden trail is open to any editor, simply claiming it is not.
		jsonRequest("editor cannot claim an unridden trail without confirming it", http.MethodPatch,
			"/api/collections/trails/records/"+draftTrailID, `{"owner":"`+otherEditorID+`"}`, otherEditorID, http.StatusNotFound),
		jsonRequest("owner cannot hand a trail to someone else", http.MethodPatch,
			"/api/collections/trails/records/"+riddenTrailID, `{"owner":"`+otherEditorID+`"}`, editorID, http.StatusNotFound),
		jsonRequest("admin can transfer a trail", http.MethodPatch,
			"/api/collections/trails/records/"+riddenTrailID, `{"owner":"`+otherEditorID+`"}`, adminID, http.StatusOK),

		jsonRequest("user cannot rate in someone else's name", http.MethodPost, "/api/collections/trail_ratings/records",
			`{"trail":"`+draftTrailID+`","user":"`+adminID+`","rating":1}`, viewerID, http.StatusBadRequest),
		jsonRequest("user cannot hand their rating to someone else", http.MethodPatch,
			"/api/collections/trail_ratings/records/"+editorRatingID, `{"user":"`+viewerID+`"}`, editorID, http.StatusNotFound),

		jsonRequest("user cannot comment in someone else's name", http.MethodPost, "/api/collections/trail_comments/records",
			`{"trail":"`+draftTrailID+`","user":"`+adminID+`","comment":"hi"}`, viewerID, http.StatusBadRequest),
		jsonRequest("user can comment in their own name", http.MethodPost, "/api/collections/trail_comments/records",
			`{"trail":"`+draftTrailID+`","user":"`+viewerID+`","comment":"hi"}`, viewerID, http.StatusOK),
		jsonRequest("user cannot hand their comment to someone else", http.MethodPatch,
			"/api/collections/trail_comments/records/"+viewerCommentID, `{"user":"`+adminID+`"}`, viewerID, http.StatusNotFound),
		jsonRequest("user can still edit their own comment", http.MethodPatch,
			"/api/collections/trail_comments/records/"+viewerCommentID, `{"comment":"edited"}`, viewerID, http.StatusOK),
	} {
		s.Test(t)
	}
}

// An unridden trail is a proposal any editor may edit. Whoever confirms it
// (ticks "ridden") vouches for its details and becomes its owner, which from
// then on locks it to them and to admins. Viewers can neither edit nor
// confirm.
func TestConfirmingATrailTransfersOwnership(t *testing.T) {
	confirm := jsonRequest("confirming someone else's unridden trail makes you its owner", http.MethodPatch,
		"/api/collections/trails/records/"+draftTrailID, `{"ridden":true}`, otherEditorID, http.StatusOK)
	confirm.ExpectedContent = []string{`"owner":"` + otherEditorID + `"`, `"ridden":true`}

	editOnly := jsonRequest("editing an unridden trail without confirming it keeps its owner", http.MethodPatch,
		"/api/collections/trails/records/"+draftTrailID, `{"name":"better name"}`, otherEditorID, http.StatusOK)
	editOnly.ExpectedContent = []string{`"owner":"` + editorID + `"`, `"ridden":false`}

	ownConfirm := jsonRequest("confirming your own trail keeps you as owner", http.MethodPatch,
		"/api/collections/trails/records/"+draftTrailID, `{"ridden":true}`, editorID, http.StatusOK)
	ownConfirm.ExpectedContent = []string{`"owner":"` + editorID + `"`}

	reconfirm := jsonRequest("saving an already ridden trail does not transfer it", http.MethodPatch,
		"/api/collections/trails/records/"+riddenTrailID, `{"ridden":true}`, adminID, http.StatusOK)
	reconfirm.ExpectedContent = []string{`"owner":"` + editorID + `"`}

	// After the confirmation the trail is ridden and belongs to the confirmer,
	// so its previous owner may no longer edit it.
	previousOwner := jsonRequest("the previous owner loses the trail once someone confirms it", http.MethodPatch,
		"/api/collections/trails/records/"+draftTrailID, `{"name":"mine again"}`, editorID, http.StatusNotFound)
	previousOwner.BeforeTestFunc = func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
		trail, err := app.FindRecordById("trails", draftTrailID)
		if err != nil {
			t.Fatal(err)
		}
		// Same effect as the confirm scenario above, without going through HTTP.
		trail.Set("ridden", true)
		trail.Set("owner", otherEditorID)
		if err := app.Save(trail); err != nil {
			t.Fatal(err)
		}
		previousOwner.Headers["Authorization"] = authHeader(t, app, editorID)["Authorization"]
	}

	viewerConfirm := jsonRequest("viewer cannot confirm an unridden trail", http.MethodPatch,
		"/api/collections/trails/records/"+draftTrailID, `{"ridden":true}`, viewerID, http.StatusNotFound)

	for _, s := range []tests.ApiScenario{confirm, editOnly, ownConfirm, reconfirm, previousOwner, viewerConfirm} {
		s.Test(t)
	}
}

// Production collections were created by an earlier version of the app. The
// startup setup must bring their access rules up to date, so that a rule
// change ships with a deploy instead of being made by hand in the dashboard.
func TestStartupUpdatesRulesOfExistingCollections(t *testing.T) {
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Cleanup()

	names := []string{"trails", "trail_ratings", "trail_comments", "rating_average", "users"}
	type rules [5]string
	rulesOf := func(name string) rules {
		c, err := app.FindCollectionByNameOrId(name)
		if err != nil {
			t.Fatal(err)
		}
		deref := func(s *string) string {
			if s == nil {
				return "<superusers only>"
			}
			return *s
		}
		return rules{deref(c.ListRule), deref(c.ViewRule), deref(c.CreateRule), deref(c.UpdateRule), deref(c.DeleteRule)}
	}

	// A fresh install defines the expected rules.
	setupCollections(t, app)
	want := map[string]rules{}
	for _, name := range names {
		want[name] = rulesOf(name)
	}

	// Simulate an old deployment: every rule wide open.
	open := ""
	for _, name := range names {
		c, _ := app.FindCollectionByNameOrId(name)
		c.ListRule, c.ViewRule, c.CreateRule, c.UpdateRule, c.DeleteRule = &open, &open, &open, &open, &open
		if err := app.Save(c); err != nil {
			t.Fatal(err)
		}
	}

	// Next startup.
	setupCollections(t, app)
	for _, name := range names {
		if got := rulesOf(name); got != want[name] {
			t.Errorf("%s rules after restart = %q\nwant %q", name, got, want[name])
		}
	}
}

// A GPX file the tile pipeline cannot read must be refused at upload, or the
// trail would exist in PocketBase but never show on the map, where it could
// not even be found to be deleted.
func TestTrailUploadRejectsUnusableGPX(t *testing.T) {
	notGPX := `<?xml version="1.0"?><kml><Document/></kml>`

	create := func(name, gpx string, status int) tests.ApiScenario {
		body, headers := trailUpload(editorID, gpx)
		return scenario(tests.ApiScenario{
			Name:            name,
			Method:          http.MethodPost,
			URL:             "/api/collections/trails/records",
			Body:            body,
			Headers:         headers,
			ExpectedStatus:  status,
			ExpectedContent: []string{""},
		}, editorID)
	}
	replaceFile := func(name, gpx string, status int) tests.ApiScenario {
		body, headers := multipartBody(nil, gpx)
		return scenario(tests.ApiScenario{
			Name:            name,
			Method:          http.MethodPatch,
			URL:             "/api/collections/trails/records/" + riddenTrailID,
			Body:            body,
			Headers:         headers,
			ExpectedStatus:  status,
			ExpectedContent: []string{""},
		}, editorID)
	}

	for _, s := range []tests.ApiScenario{
		create("upload of a route-only GPX is refused", routeOnlyGPX, http.StatusBadRequest),
		create("upload of XML that is not GPX is refused", notGPX, http.StatusBadRequest),
		replaceFile("replacing the file with a route-only GPX is refused", routeOnlyGPX, http.StatusBadRequest),
		replaceFile("replacing the file with a valid GPX is accepted", testGPX, http.StatusOK),
	} {
		s.Test(t)
	}
}

// /api/auth/validate is the ForwardAuth check in front of BRouter: only
// editors and admins with a genuine token may compute routes.
func TestForwardAuthValidation(t *testing.T) {
	validate := func(name, asUser string, status int) tests.ApiScenario {
		s := jsonRequest(name, http.MethodGet, "/api/auth/validate", "", "", status)
		s.BeforeTestFunc = func(t testing.TB, app *tests.TestApp, e *core.ServeEvent) {
			apiHandlers.NewAuthHandler(NewAuthService(&config.Config{})).SetupRoutes(e, app)
			if asUser != "" {
				s.Headers["Authorization"] = "Bearer " + authHeader(t, app, asUser)["Authorization"]
			}
		}
		return s
	}

	forged := validate("token with a forged signature", "", http.StatusUnauthorized)
	forged.Headers["Authorization"] = "Bearer eyJhbGciOiJIUzI1NiJ9.eyJpZCI6ImVkaXRvcjAwMDAwMDAwMSJ9.c2lnbmF0dXJl"

	for _, s := range []tests.ApiScenario{
		validate("no token", "", http.StatusUnauthorized),
		validate("viewer may not route", viewerID, http.StatusUnauthorized),
		validate("editor may route", editorID, http.StatusOK),
		forged,
	} {
		s.Test(t)
	}
}
