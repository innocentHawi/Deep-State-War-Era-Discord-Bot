package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// appwriteArtwork holds the bucket's file-list URL, authentication details and HTTP client used to request artwork metadata from Appwrite.
type appwriteArtwork struct {
	filesURL  string
	projectID string
	apiKey    string
	client    *http.Client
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
		filesURL:  endpoint + "/storage/buckets/" + url.PathEscape(bucketID) + "/files",
		projectID: projectID,
		apiKey:    apiKey,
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
	const maxArtworkBytes = 5 << 20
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

// refreshRotation fetches eligible Appwrite file IDs and safely updates the rotation.
func (a *appwriteArtwork) refreshRotation(ctx context.Context, rotation *welcomeRotation) {
	// Limit the metadata listing to ten seconds, independently of artwork downloads.
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	files, err := a.listFiles(listCtx)
	// Cancellation of the parent context stops refreshes without changing the pool.
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		// An empty pool tells the sender to use the bundled banner after a listing failure.
		rotation.replaceFiles(nil)
		log.Printf("Could not refresh Appwrite artwork, using bundled banner: %v", err)
		return
	}

	// Keep only PNG/GIF entries with a usable file ID.
	var ids []string
	for _, file := range files {
		if file.ID != "" && (file.MIMEType == "image/png" || file.MIMEType == "image/gif") {
			ids = append(ids, file.ID)
		}
	}

	// Preserve the current shuffle when the file list has not changed.
	if rotation.replaceFiles(ids) {
		log.Printf("Appwrite welcome rotation updated: %d files", len(ids))
	}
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
