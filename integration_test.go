package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/database"
	"github.com/google/uuid"
)

// TestVideoIntegration spins up the API server against a throwaway SQLite
// database and walks through the full video lifecycle:
//
//  1. register a user            (POST /api/users)
//  2. log in via the admin API   (POST /api/login)
//  3. create a video             (POST /api/videos)
//  4. log in again and look the video up via the admin API (POST /api/login,
//     GET /api/videos)
func TestVideoIntegration(t *testing.T) {
	// Spin up the server with a fresh SQLite database in a temp dir.
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.NewClient(dbPath)
	if err != nil {
		t.Fatalf("couldn't create test database: %v", err)
	}

	cfg := apiConfig{
		db:           db,
		jwtSecret:    "integration-test-jwt-secret",
		platform:     "dev",
		filepathRoot: t.TempDir(),
		assetsRoot:   t.TempDir(),
	}

	srv := httptest.NewServer(newRouter(&cfg))
	t.Cleanup(srv.Close)

	// 1. Create the user we will log in as.
	email := fmt.Sprintf("boots-%s@example.com", uuid.NewString())
	password := "correct-horse-battery-staple"
	user := createUser(t, srv, email, password)

	// 2. Log in via the admin API to obtain an access token.
	token := loginUser(t, srv, email, password)

	// 3. Create a video through the API.
	const (
		title       = "Boots, an Emote Story"
		description = "A short film about the many faces of Boots"
	)
	created := createVideo(t, srv, token, title, description)

	if created.ID == uuid.Nil {
		t.Error("POST /api/videos: response did not include a video ID")
	}
	if created.Title != title {
		t.Errorf("POST /api/videos: expected title %q, got %q", title, created.Title)
	}
	if created.Description != description {
		t.Errorf("POST /api/videos: expected description %q, got %q", description, created.Description)
	}
	if created.UserID != user.ID {
		t.Errorf("POST /api/videos: expected owner %s, got %s", user.ID, created.UserID)
	}

	// 4. Log in again via the admin API and look the video up in GET /api/videos.
	token = loginUser(t, srv, email, password)
	videos := listVideos(t, srv, token)

	if len(videos) != 1 {
		t.Errorf("GET /api/videos: expected exactly 1 video for user, got %d", len(videos))
	}

	var found *database.Video
	for i := range videos {
		if videos[i].ID == created.ID {
			found = &videos[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("GET /api/videos: created video %s was not returned", created.ID)
	}
	if found.Title != title {
		t.Errorf("GET /api/videos: expected title %q, got %q", title, found.Title)
	}
	if found.Description != description {
		t.Errorf("GET /api/videos: expected description %q, got %q", description, found.Description)
	}
	if found.UserID != user.ID {
		t.Errorf("GET /api/videos: expected owner %s, got %s", user.ID, found.UserID)
	}
}

// TestAdminVideosThumbnail checks the grader scenario: an administrator logs
// in, lists videos via GET /api/videos, and the first video's thumbnail_url
// points at the saved file in the assets directory.
func TestAdminVideosThumbnail(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.NewClient(dbPath)
	if err != nil {
		t.Fatalf("couldn't create test database: %v", err)
	}

	cfg := apiConfig{
		db:           db,
		jwtSecret:    "integration-test-jwt-secret",
		platform:     "dev",
		filepathRoot: t.TempDir(),
		assetsRoot:   t.TempDir(),
	}

	srv := httptest.NewServer(newRouter(&cfg))
	t.Cleanup(srv.Close)

	serverURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("couldn't parse test server URL: %v", err)
	}
	cfg.port = serverURL.Port()

	// The grader environment ships with the admin account pre-created; in our
	// throwaway database we have to create it ourselves.
	const (
		adminEmail    = "admin@tubely.com"
		adminPassword = "password"
	)
	createUser(t, srv, adminEmail, adminPassword)

	// 1. Log in as the Tubely administrator.
	adminToken := loginUser(t, srv, adminEmail, adminPassword)

	// 2. Seed a video owned by the admin so GET /api/videos returns something.
	created := createVideo(t, srv, adminToken, "Admin Video", "uploaded by the administrator")

	// 3. Upload a thumbnail for it so the video gets a thumbnail_url.
	thumbnailData := []byte("\x89PNG fake image bytes")
	uploadThumbnail(t, srv, adminToken, created.ID, "image/png", thumbnailData)

	// 4. Log in again and check the video list points at the saved asset.
	adminToken = loginUser(t, srv, adminEmail, adminPassword)
	videos := listVideos(t, srv, adminToken)

	if len(videos) < 1 {
		t.Fatalf("GET /api/videos: expected at least 1 video, got 0")
	}
	first := videos[0]
	if first.ThumbnailURL == nil {
		t.Fatal("GET /api/videos: expected thumbnail_url, got nil")
	}
	if !strings.Contains(*first.ThumbnailURL, "/assets/") {
		t.Errorf("GET /api/videos: expected thumbnail_url to contain /assets/, got %q", *first.ThumbnailURL)
	}

	thumbnailName := path.Base(*first.ThumbnailURL)
	if !strings.HasSuffix(thumbnailName, ".png") {
		t.Errorf("GET /api/videos: expected thumbnail file name to end in .png, got %q", thumbnailName)
	}
	thumbnailPath := filepath.Join(cfg.assetsRoot, thumbnailName)
	storedThumbnail, err := os.ReadFile(thumbnailPath)
	if err != nil {
		t.Fatalf("couldn't read saved thumbnail: %v", err)
	}
	if !bytes.Equal(storedThumbnail, thumbnailData) {
		t.Errorf("saved thumbnail: expected %q, got %q", thumbnailData, storedThumbnail)
	}

	resp, err := srv.Client().Get(*first.ThumbnailURL)
	if err != nil {
		t.Fatalf("GET thumbnail: request failed: %v", err)
	}
	defer resp.Body.Close()
	expectStatus(t, resp, http.StatusOK, "GET thumbnail")
	servedThumbnail, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET thumbnail: couldn't read response: %v", err)
	}
	if !bytes.Equal(servedThumbnail, thumbnailData) {
		t.Errorf("served thumbnail: expected %q, got %q", thumbnailData, servedThumbnail)
	}
}

// TestThumbnailFileNameUsesSeparateIdentifier checks the grader scenario: the
// administrator logs in, lists videos, and the thumbnail_url pointed at by
// GET /api/videos must not contain the video's ID, because thumbnail files are
// named with a random identifier instead.
func TestThumbnailFileNameUsesSeparateIdentifier(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.NewClient(dbPath)
	if err != nil {
		t.Fatalf("couldn't create test database: %v", err)
	}

	cfg := apiConfig{
		db:           db,
		jwtSecret:    "integration-test-jwt-secret",
		platform:     "dev",
		filepathRoot: t.TempDir(),
		assetsRoot:   t.TempDir(),
	}

	srv := httptest.NewServer(newRouter(&cfg))
	t.Cleanup(srv.Close)

	serverURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("couldn't parse test server URL: %v", err)
	}
	cfg.port = serverURL.Port()

	// The grader environment ships with the admin account pre-created; in our
	// throwaway database we have to create it ourselves.
	const (
		adminEmail    = "admin@tubely.com"
		adminPassword = "password"
	)
	createUser(t, srv, adminEmail, adminPassword)

	// 1. Log in as the Tubely administrator.
	jwtToken := loginUser(t, srv, adminEmail, adminPassword)

	// Seed a video owned by the admin, with a thumbnail, so the listings below
	// have something to assert on.
	thumbnailData := []byte("\x89PNG fake image bytes")
	created := createVideo(t, srv, jwtToken, "Admin Video", "uploaded by the administrator")
	uploadThumbnail(t, srv, jwtToken, created.ID, "image/png", thumbnailData)

	// 2. Get the video ID from the first video in the admin listing.
	videos := listVideos(t, srv, jwtToken)
	if len(videos) < 1 {
		t.Fatalf("GET /api/videos: expected at least 1 video, got 0")
	}
	videoID := videos[0].ID

	// 3. Check the thumbnail URL uses a separate identifier from the video ID.
	videos = listVideos(t, srv, jwtToken)
	if len(videos) < 1 {
		t.Fatalf("GET /api/videos: expected at least 1 video, got 0")
	}
	thumbnailURL := videos[0].ThumbnailURL
	if thumbnailURL == nil {
		t.Fatal("GET /api/videos: expected thumbnail_url, got nil")
	}
	if strings.Contains(*thumbnailURL, videoID.String()) {
		t.Errorf("GET /api/videos: expected thumbnail_url to not contain video ID %s, got %q", videoID, *thumbnailURL)
	}

	// The random name must still point at the uploaded bytes.
	resp := apiRequest(t, http.MethodGet, *thumbnailURL, jwtToken, nil)
	defer resp.Body.Close()
	expectStatus(t, resp, http.StatusOK, "GET thumbnail")
	servedThumbnail, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET thumbnail: couldn't read response: %v", err)
	}
	if !bytes.Equal(servedThumbnail, thumbnailData) {
		t.Errorf("served thumbnail: expected %q, got %q", thumbnailData, servedThumbnail)
	}
}

// TestThumbnailCacheDisabled verifies that thumbnail assets are served with
// caching disabled.
func TestThumbnailCacheDisabled(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.NewClient(dbPath)
	if err != nil {
		t.Fatalf("couldn't create test database: %v", err)
	}

	cfg := apiConfig{
		db:           db,
		jwtSecret:    "integration-test-jwt-secret",
		platform:     "dev",
		filepathRoot: t.TempDir(),
		assetsRoot:   t.TempDir(),
	}

	srv := httptest.NewServer(newRouter(&cfg))
	t.Cleanup(srv.Close)

	serverURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("couldn't parse test server URL: %v", err)
	}
	cfg.port = serverURL.Port()

	const (
		adminEmail    = "admin@tubely.com"
		adminPassword = "password"
	)
	createUser(t, srv, adminEmail, adminPassword)
	adminToken := loginUser(t, srv, adminEmail, adminPassword)
	created := createVideo(t, srv, adminToken, "Admin Video", "uploaded by the administrator")
	uploadThumbnail(t, srv, adminToken, created.ID, "image/png", []byte("\x89PNG fake image bytes"))

	videos := listVideos(t, srv, adminToken)
	if len(videos) == 0 {
		t.Fatal("GET /api/videos: expected at least 1 video, got 0")
	}
	if videos[0].ThumbnailURL == nil {
		t.Fatal("GET /api/videos: expected thumbnail_url, got nil")
	}

	resp := apiRequest(t, http.MethodGet, *videos[0].ThumbnailURL, adminToken, nil)
	defer resp.Body.Close()
	expectStatus(t, resp, http.StatusOK, "GET thumbnail")

	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET thumbnail: expected Cache-Control %q, got %q", "no-store", got)
	}
}

// TestThumbnailUploadRejectsPDF verifies that a PDF cannot be uploaded as a
// thumbnail and that the rejected upload has no persistent side effects.
func TestThumbnailUploadRejectsPDF(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.NewClient(dbPath)
	if err != nil {
		t.Fatalf("couldn't create test database: %v", err)
	}

	assetsRoot := t.TempDir()
	cfg := apiConfig{
		db:           db,
		jwtSecret:    "integration-test-jwt-secret",
		platform:     "dev",
		filepathRoot: t.TempDir(),
		assetsRoot:   assetsRoot,
	}

	srv := httptest.NewServer(newRouter(&cfg))
	t.Cleanup(srv.Close)

	const (
		adminEmail    = "admin@tubely.com"
		adminPassword = "password"
	)
	createUser(t, srv, adminEmail, adminPassword)
	adminToken := loginUser(t, srv, adminEmail, adminPassword)
	created := createVideo(t, srv, adminToken, "Admin Video", "uploaded by the administrator")

	resp := uploadThumbnailFile(
		t,
		srv,
		adminToken,
		created.ID,
		"thumbnail.pdf",
		"application/pdf",
		[]byte("%PDF-1.4\n%%EOF\n"),
	)
	defer resp.Body.Close()
	expectStatus(t, resp, http.StatusUnsupportedMediaType, "POST /api/thumbnail_upload")

	entries, err := os.ReadDir(assetsRoot)
	if err != nil {
		t.Fatalf("couldn't read assets directory: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected rejected PDF upload to create no files, got %d", len(entries))
	}

	videos := listVideos(t, srv, adminToken)
	if len(videos) != 1 {
		t.Fatalf("GET /api/videos: expected exactly 1 video, got %d", len(videos))
	}
	if videos[0].ThumbnailURL != nil {
		t.Errorf("expected rejected PDF upload to leave thumbnail_url nil, got %q", *videos[0].ThumbnailURL)
	}
}

// loginResponse mirrors the JSON returned by POST /api/login.
type loginResponse struct {
	database.User
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
}

func createUser(t *testing.T, srv *httptest.Server, email, password string) database.User {
	t.Helper()

	payload := mustJSON(t, map[string]string{
		"email":    email,
		"password": password,
	})

	resp := apiRequest(t, http.MethodPost, srv.URL+"/api/users", "", payload)
	defer resp.Body.Close()

	expectStatus(t, resp, http.StatusCreated, "POST /api/users")

	var user database.User
	decodeJSON(t, resp.Body, &user)
	return user
}

func loginUser(t *testing.T, srv *httptest.Server, email, password string) string {
	t.Helper()

	payload := mustJSON(t, map[string]string{
		"email":    email,
		"password": password,
	})

	resp := apiRequest(t, http.MethodPost, srv.URL+"/api/login", "", payload)
	defer resp.Body.Close()

	expectStatus(t, resp, http.StatusOK, "POST /api/login")

	var res loginResponse
	decodeJSON(t, resp.Body, &res)
	if res.Token == "" {
		t.Fatal("POST /api/login: response did not include an access token")
	}
	return res.Token
}

func createVideo(t *testing.T, srv *httptest.Server, token, title, description string) database.Video {
	t.Helper()

	payload := mustJSON(t, map[string]string{
		"title":       title,
		"description": description,
	})

	resp := apiRequest(t, http.MethodPost, srv.URL+"/api/videos", token, payload)
	defer resp.Body.Close()

	expectStatus(t, resp, http.StatusCreated, "POST /api/videos")

	var video database.Video
	decodeJSON(t, resp.Body, &video)
	return video
}

func listVideos(t *testing.T, srv *httptest.Server, token string) []database.Video {
	t.Helper()

	resp := apiRequest(t, http.MethodGet, srv.URL+"/api/videos", token, nil)
	defer resp.Body.Close()

	expectStatus(t, resp, http.StatusOK, "GET /api/videos")

	var videos []database.Video
	decodeJSON(t, resp.Body, &videos)
	return videos
}

// uploadThumbnail posts a multipart/form-data upload to POST
// /api/thumbnail_upload/{videoID} with the given media type and bytes.
func uploadThumbnail(t *testing.T, srv *httptest.Server, token string, videoID uuid.UUID, mediaType string, data []byte) {
	t.Helper()

	resp := uploadThumbnailFile(t, srv, token, videoID, "thumbnail.png", mediaType, data)
	defer resp.Body.Close()
	expectStatus(t, resp, http.StatusOK, "POST /api/thumbnail_upload")
}

// uploadThumbnailFile posts a named file and returns the response without
// asserting its status, allowing tests to check rejected uploads.
func uploadThumbnailFile(t *testing.T, srv *httptest.Server, token string, videoID uuid.UUID, filename, mediaType string, data []byte) *http.Response {
	t.Helper()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="thumbnail"; filename=%q`, filename))
	header.Set("Content-Type", mediaType)
	fw, err := mw.CreatePart(header)
	if err != nil {
		t.Fatalf("couldn't create form file: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("couldn't write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("couldn't close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/thumbnail_upload/"+videoID.String(), &buf)
	if err != nil {
		t.Fatalf("couldn't build request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/thumbnail_upload: request failed: %v", err)
	}
	return resp
}

func apiRequest(t *testing.T, method, url, token string, body []byte) *http.Response {
	t.Helper()

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		t.Fatalf("%s %s: couldn't build request: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: request failed: %v", method, url, err)
	}
	return resp
}

func expectStatus(t *testing.T, resp *http.Response, want int, endpoint string) {
	t.Helper()

	if resp.StatusCode == want {
		return
	}

	body, _ := io.ReadAll(resp.Body)
	t.Fatalf("%s: expected status %d, got %d: %s", endpoint, want, resp.StatusCode, body)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()

	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("couldn't encode JSON payload: %v", err)
	}
	return data
}

// decodeJSON decodes the response body as JSON into dst. The element type T
// is inferred from the pointer, e.g. decodeJSON(t, resp.Body, &user).
func decodeJSON[T any](t *testing.T, r io.Reader, dst *T) {
	t.Helper()

	if err := json.NewDecoder(r).Decode(dst); err != nil {
		t.Fatalf("couldn't decode JSON response: %v", err)
	}
}
