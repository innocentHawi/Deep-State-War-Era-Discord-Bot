package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxArtworkBytes is the shared 5 MiB limit for artwork uploads and downloads.
const maxArtworkBytes = 5 << 20

// appwriteArtwork holds the bucket's file-list URL, authentication details and HTTP client used to request artwork metadata from Appwrite.
type appwriteArtwork struct {
	filesURL              string
	projectID             string
	apiKey                string
	client                *http.Client
	refreshMu             sync.Mutex           // Serialize background and post-upload rotation refreshes.
	quotaRowsURL          string               // Appwrite rows endpoint used to reserve daily artwork-change slots.
	joinRoleRowsURL       string               // Appwrite rows endpoint for saved join-role settings.
	battleSettingsRowsURL string               // Appwrite rows endpoint for saved battle settings.
	feedStateRowsURL      string               // Appwrite rows endpoint for saved feed state.
	receptionStateRowsURL string               // Appwrite rows endpoint for saved reception state.
	accountLinksRowsURL   string               // Appwrite rows endpoint for verified Discord-to-War Era account links.
	mediaWriteMu          sync.Mutex           // Protect the per-user cooldown map from concurrent commands.
	mediaWriteAfter       map[string]time.Time // Earliest next write attempt for each user.
}

// appwriteFile contains only the file metadata needed by the bot.
// The JSON tags map Appwrite's response fields to these Go fields.
type appwriteFile struct {
	ID       string `json:"$id"`
	Name     string `json:"name"`
	MIMEType string `json:"mimeType"`
}

// appwriteArtworkFromEnv creates the optional Appwrite connection settings.
// A nil result with no error means Appwrite has not been configured.
func appwriteArtworkFromEnv() (*appwriteArtwork, error) {
	// Remove surrounding whitespace and trailing endpoint slashes before building URLs.
	endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("APPWRITE_ENDPOINT")), "/")
	projectID := strings.TrimSpace(os.Getenv("APPWRITE_PROJECT_ID"))
	bucketID := strings.TrimSpace(os.Getenv("APPWRITE_BUCKET_ID"))
	apiKey := strings.TrimSpace(os.Getenv("APPWRITE_API_KEY"))

	// All settings absent disables Appwrite; a partial configuration is an error.
	if endpoint == "" && projectID == "" && bucketID == "" && apiKey == "" {
		return nil, nil
	}
	if endpoint == "" || projectID == "" || bucketID == "" || apiKey == "" {
		return nil, fmt.Errorf("set all four Appwrite environment variables")
	}

	// Accept only an HTTPS API root at /v1, without embedded credentials,
	//query parameters, or a fragment.
	apiURL, err := url.Parse(endpoint)
	if err != nil || apiURL.Scheme != "https" || apiURL.Hostname() == "" ||
		apiURL.Path != "/v1" || apiURL.User != nil || apiURL.RawQuery != "" ||
		apiURL.Fragment != "" {
		return nil, fmt.Errorf("APPWRITE_ENDPOINT must be an HTTPS API endpoint ending in /v1")
	}

	return &appwriteArtwork{
		// Escape the bucket ID so it is included as a single URL path segment.
		filesURL:     endpoint + "/storage/buckets/" + url.PathEscape(bucketID) + "/files",
		quotaRowsURL: endpoint + "/tablesdb/deep-state/tables/media-write-slots/rows",
		// Store join-role settings in their dedicated Appwrite table.
		joinRoleRowsURL: endpoint + "/tablesdb/deep-state/tables/join-role-settings/rows",
		// Store battle settings in their dedicated Appwrite table.
		battleSettingsRowsURL: endpoint + "/tablesdb/deep-state/tables/battle-settings/rows",
		// Store feed state in its dedicated Appwrite table.
		feedStateRowsURL: endpoint + "/tablesdb/deep-state/tables/feed-state/rows",
		// Store reception state in its dedicated Appwrite table.
		receptionStateRowsURL: endpoint + "/tablesdb/deep-state/tables/reception-state/rows",
		// Keep verified account links in their dedicated table.
		accountLinksRowsURL: endpoint + "/tablesdb/deep-state/tables/warera-account-links/rows",
		projectID:           projectID,
		apiKey:              apiKey,
		client: &http.Client{
			// Limit each request to five seconds, including reading its response body.
			Timeout: 30 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// Keep authentication headers from being forwarded to a redirect target.
				// Return the redirect response itself so the caller can reject its status.
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// listFiles collects file metadata from every page in the configured bucket.
// It returns an error rather than a partial list if any page fails.
func (artwork *appwriteArtwork) listFiles(ctx context.Context) ([]appwriteFile, error) {
	const pageSize = 100
	var files []appwriteFile
	var after string // The last file ID from the previous page; empty on the first request.

	for {
		// Appwrite expects each query as JSON in a repeated queries[] URL parameter.
		query := url.Values{}
		query.Add("queries[]", fmt.Sprintf(`{"method":"limit","values":[%d]}`, pageSize))
		if after != "" {
			// Encode the cursor as JSON so special characters in a file ID are escaped.
			cursor, err := json.Marshal([]string{after})
			if err != nil {
				return nil, err
			}
			query.Add("queries[]", `{"method":"cursorAfter","values":`+string(cursor)+`}`)
		}

		// Attach the caller's context so cancellation or its deadline can stop the request.
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, artwork.filesURL+"?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		// Identify the project and authenticate with the configured API key.
		req.Header.Set("X-Appwrite-Project", artwork.projectID)
		req.Header.Set("X-Appwrite-Key", artwork.apiKey)

		response, err := artwork.client.Do(req)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			// Close unsuccessful responses too, releasing the connection's resources.
			response.Body.Close()
			return nil, fmt.Errorf("Appwrite list files returned HTTP %d", response.StatusCode)
		}

		// Decode only the files field; other Appwrite response fields are not needed.
		var page struct {
			Files []appwriteFile `json:"files"`
		}
		// Read at most 1 MiB of JSON per page and close the body before the next request.
		err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&page)
		response.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("decode Appwrite file list: %w", err)
		}
		// An empty array is a valid empty page; a missing or null list is an error.
		if page.Files == nil {
			return nil, fmt.Errorf("Appwrite response is missing the files list")
		}

		// Accumulate this page. A page below the requested limit marks the end.
		files = append(files, page.Files...)
		if len(page.Files) < pageSize {
			return files, nil
		}

		// Continue after the last file, rejecting an empty or unchanged cursor
		// so a non-advancing response cannot keep this loop running indefinitely.
		next := page.Files[len(page.Files)-1].ID
		if next == "" || next == after {
			return nil, fmt.Errorf("Appwrite file listing did not advance")
		}
		after = next
	}
}

// downloadFile downloads one artwork file and returns its bytes and detected extension.
// Only PNG or GIF content up to 5 MiB is accepted; failures return no file data.
func (artwork *appwriteArtwork) downloadFile(ctx context.Context, fileID string) ([]byte, string, error) {
	// Escape the file ID before adding it to the bucket's download URL.
	endpoint := artwork.filesURL + "/" + url.PathEscape(fileID) + "/download"
	// The caller's context allows cancellation or a deadline to stop the download.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	// Identify the Appwrite project and authenticate using the configured API key.
	req.Header.Set("X-Appwrite-Project", artwork.projectID)
	req.Header.Set("X-Appwrite-Key", artwork.apiKey)

	// Send the request using the client's timeout and redirect policy.
	response, err := artwork.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	// Release the response body on every return path after a successful request.
	defer response.Body.Close()

	// Reject unsuccessful responses before treating their bodies as artwork.
	if response.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("Appwrite download returned HTTP %d", response.StatusCode)
	}

	// Read at most 5 MiB plus one byte: the extra byte detects oversized files
	// without loading the entire response into memory.
	data, err := io.ReadAll(io.LimitReader(response.Body, maxArtworkBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("reading Appwrite artwork after %d bytes: %w", len(data), err)
	}
	if len(data) > maxArtworkBytes {
		return nil, "", fmt.Errorf("artwork exceeds 5 MiB")
	}

	// Inspect the downloaded bytes instead of trusting the filename or response header.
	// Return the matching extension so the caller can label the attachment correctly.
	switch http.DetectContentType(data) {
	case "image/png":
		return data, ".png", nil
	case "image/gif":
		return data, ".gif", nil
	default:
		return nil, "", fmt.Errorf("artwork must be a PNG or GIF")
	}
}

// listWelcomeFiles shares the welcome-artwork timeout and filter between callers.
func (a *appwriteArtwork) listWelcomeFiles(ctx context.Context) ([]appwriteFile, error) {
	// Limit the metadata listing to ten seconds, independently of artwork downloads.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	files, err := a.listFiles(ctx)
	if err != nil {
		return nil, err
	}

	// Remove entries without a usable ID or a supported PNG/GIF MIME type.
	files = slices.DeleteFunc(files, func(file appwriteFile) bool {
		return file.ID == "" || (file.MIMEType != "image/png" && file.MIMEType != "image/gif")
	})
	return files, nil
}

// refreshRotation fetches eligible Appwrite file IDs and safely updates the rotation.
func (a *appwriteArtwork) refreshRotation(ctx context.Context, rotation *welcomeRotation) error {
	// Hold the lock through listing and replacement so refresh results cannot apply out of order.
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	files, err := a.listWelcomeFiles(ctx)
	// Cancellation of the parent context stops refreshes without changing the pool.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// An empty pool tells the sender to use the bundled banner after a listing failure.
		rotation.replaceFiles(nil)
		log.Printf("Could not refresh Appwrite artwork, using bundled banner: %v", err)
		return err
	}

	// Extract IDs from the already filtered list for the shuffle pool.
	ids := make([]string, 0, len(files))
	for _, file := range files {
		ids = append(ids, file.ID)
	}

	// Preserve the current shuffle when the file list has not changed.
	if rotation.replaceFiles(ids) {
		log.Printf("Appwrite welcome rotation updated: %d files", len(ids))
	}
	return nil
}

// createFile uploads artwork using the interaction ID as its Appwrite file ID.
func (a *appwriteArtwork) createFile(ctx context.Context, id, name string, data []byte) error {
	// Build the multipart body with the required fileId and file fields.
	var body bytes.Buffer
	form := multipart.NewWriter(&body)

	if err := form.WriteField("fileId", id); err != nil {
		return err
	}
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		return err
	}
	if _, err := part.Write(data); err != nil {
		return err
	}
	// Finish the multipart boundary before sending the request.
	if err := form.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.filesURL, &body)
	if err != nil {
		return err
	}
	// Include the boundary in Content-Type and authenticate only this Appwrite request.
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// Only HTTP 201 confirms that Appwrite created the file.
	if res.StatusCode != http.StatusCreated {
		return fmt.Errorf("Appwrite upload returned %w", mediaHTTPError(res.StatusCode))
	}
	return nil
}

// deleteFile returns true when a file is deleted, or false without an error if it is already missing.
func (a *appwriteArtwork) deleteFile(ctx context.Context, id string) (bool, error) {
	// Escape the file ID and attach the caller's cancellation or deadline to the request.
	endpoint := a.filesURL + "/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return false, err
	}
	// Authenticate the deletion in the configured Appwrite project.
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusNoContent:
		// HTTP 204 confirms the file was deleted.
		return true, nil
	case http.StatusNotFound:
		// Inspect up to 4 KiB to distinguish a missing file from other 404 errors,
		// such as a missing bucket. A file may disappear after it was listed.
		var detail struct {
			Type string `json:"type"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&detail); err == nil &&
			detail.Type == "storage_file_not_found" {
			return false, nil
		}
	}

	return false, fmt.Errorf("Appwrite delete returned %w", mediaHTTPError(res.StatusCode))
}

// loadJoinRoleIDs reads the server's saved join roles using its guild ID as the row ID.
// A missing row means no configured roles; other failures are returned to the caller.
func (artwork *appwriteArtwork) loadJoinRoleIDs(ctx context.Context, guildID string) ([]string, error) {
	// Limit this settings lookup to five seconds and release the timer on return.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Escape the guild ID before adding it to the table's rows endpoint.
	endpoint := artwork.joinRoleRowsURL + "/" + url.PathEscape(guildID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	// Reuse the existing Appwrite project's authentication details.
	req.Header.Set("X-Appwrite-Project", artwork.projectID)
	req.Header.Set("X-Appwrite-Key", artwork.apiKey)

	res, err := artwork.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	// Read at most 64 KiB of settings or error details.
	decoder := json.NewDecoder(io.LimitReader(res.Body, 64<<10))

	switch res.StatusCode {
	case http.StatusOK:
		// Decode only the role_ids field needed for join-role assignment.
		var row struct {
			RoleIDs []string `json:"role_ids"`
		}
		if err := decoder.Decode(&row); err != nil {
			return nil, fmt.Errorf("decode join-role settings: %w", err)
		}
		return row.RoleIDs, nil

	case http.StatusNotFound:
		// Treat only a missing row as an empty list, not a missing table or other 404.
		var detail struct {
			Type string `json:"type"`
		}
		if err := decoder.Decode(&detail); err == nil && detail.Type == "row_not_found" {
			return nil, nil
		}
	}

	return nil, fmt.Errorf("Appwrite join-role lookup returned HTTP %d", res.StatusCode)
}

// saveJoinRoleIDs saves the server's join roles using its guild ID as the row ID.
func (artwork *appwriteArtwork) saveJoinRoleIDs(ctx context.Context, guildID string, roleIDs []string) error {
	// Limit the save request to five seconds and release the timer on return.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Encode the role list inside Appwrite's required data object.
	body, err := json.Marshal(map[string]any{
		"data": map[string][]string{"role_ids": roleIDs},
	})
	if err != nil {
		return err
	}

	// Send a PUT request to the row identified by the escaped guild ID.
	endpoint := artwork.joinRoleRowsURL + "/" + url.PathEscape(guildID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	// Identify the JSON payload and authenticate with the existing Appwrite credentials.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Appwrite-Project", artwork.projectID)
	req.Header.Set("X-Appwrite-Key", artwork.apiKey)

	res, err := artwork.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// Accept either an updated row or a newly created row as a successful save.
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return fmt.Errorf("Appwrite join-role save returned HTTP %d", res.StatusCode)
	}
	return nil
}

// watchRotation refreshes the file list every five minutes until its context is canceled.
func (a *appwriteArtwork) watchRotation(ctx context.Context, rotation *welcomeRotation) {
	ticker := time.NewTicker(5 * time.Minute)
	// Release the ticker when the watcher exits.
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.refreshRotation(ctx, rotation)
		}
	}
}
