package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// warEraClient holds the API key and HTTP client shared by War Era requests.
type warEraClient struct {
	apiKey        string
	client        *http.Client
	battleHistory battleHistoryStore // Tracks round readings; initializes itself on the first reading.
}

// warEraCountry maps the country fields used by the bot to their API JSON names.
type warEraCountry struct {
	ID   string `json:"_id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

// warEraBattleSide holds a side's country identifier and number of rounds won.
type warEraBattleSide struct {
	Country        string `json:"country"`
	WonRoundsCount int    `json:"wonRoundsCount"`
}

// warEraBattle maps the battle's status, victory target, and opposing sides from JSON.
type warEraBattle struct {
	ID          string           `json:"_id"`
	IsActive    bool             `json:"isActive"`
	RoundsToWin int              `json:"roundsToWin"`
	Attacker    warEraBattleSide `json:"attacker"`
	Defender    warEraBattleSide `json:"defender"`
}

// warEraClientFromEnv returns nil when no API key is configured.
func warEraClientFromEnv() *warEraClient {
	// Ignore surrounding whitespace in the environment variable.
	apiKey := strings.TrimSpace(os.Getenv("WARERA_API_KEY"))
	if apiKey == "" {
		return nil
	}

	return &warEraClient{
		apiKey: apiKey,
		client: &http.Client{
			// Limit each request, including reading its response body, to fifteen seconds.
			Timeout: 15 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// Return redirect responses instead of forwarding the API key to another URL.
				return http.ErrUseLastResponse
			},
		},
	}
}

// getCountries calls the country-list procedure with an empty JSON object as input.
func (api *warEraClient) getCountries(ctx context.Context) ([]warEraCountry, error) {
	var countries []warEraCountry
	err := api.get(ctx, "country.getAllCountries", struct{}{}, &countries)
	return countries, err
}

// getBattle looks up one battle using the shared request and response handling.
func (api *warEraClient) getBattle(ctx context.Context, battleID string) (*warEraBattle, error) {
	var battle warEraBattle
	err := api.get(ctx, "battle.getById", map[string]string{
		"battleId": battleID,
	}, &battle)
	if err != nil {
		return nil, err
	}
	// Require the requested battle ID and both country identifiers before returning details.
	if battle.ID != battleID || battle.Attacker.Country == "" || battle.Defender.Country == "" {
		return nil, fmt.Errorf("War Era returned incomplete battle details")
	}
	return &battle, nil
}

// get sends a request and decodes the data inside War Era's tRPC response.
func (api *warEraClient) get(
	ctx context.Context,
	procedure string,
	input any,
	target any,
) error {
	// Serialize the procedure's input before placing it in the URL query string.
	inputJSON, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode War Era input: %w", err)
	}

	// URL encoding preserves JSON characters safely inside the input parameter.
	query := url.Values{}
	query.Set("input", string(inputJSON))

	endpoint := "https://api2.warera.io/trpc/" + procedure + "?" + query.Encode()
	// Attach the caller's context so cancellation or its deadline can stop the request.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("create War Era request: %w", err)
	}
	// Authenticate the request and ask for a JSON response.
	req.Header.Set("X-API-Key", api.apiKey)
	req.Header.Set("Accept", "application/json")

	res, err := api.client.Do(req)
	if err != nil {
		return fmt.Errorf("War Era request failed: %w", err)
	}
	// Release the response body on every subsequent return path.
	defer res.Body.Close()

	// Reject unsuccessful HTTP responses before decoding the tRPC payload.
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("War Era %s returned HTTP %d", procedure, res.StatusCode)
	}

	// Read at most 2 MiB plus one byte to detect oversized responses without loading them fully.
	const maxResponseBytes = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read War Era response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("War Era response exceeded 2 MiB")
	}

	// Decode the outer tRPC envelope first, leaving procedure-specific data as raw JSON.
	var response struct {
		Result *struct {
			Data json.RawMessage `json:"data"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return fmt.Errorf("decode War Era response: %w", err)
	}
	// A successful HTTP status can still contain an API-level error.
	if response.Error != nil {
		return fmt.Errorf("War Era %s: %s", procedure, response.Error.Message)
	}
	// Require result data before attempting to decode the requested response type.
	if response.Result == nil || len(response.Result.Data) == 0 {
		return fmt.Errorf("War Era %s returned no result data", procedure)
	}

	data := response.Result.Data

	// Also accept responses that wrap the result inside a "json" property.
	var wrapped struct {
		JSON json.RawMessage `json:"json"`
	}
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.JSON) > 0 {
		data = wrapped.JSON
	}

	// Treat explicit JSON null as missing data rather than a successful empty result.
	if string(data) == "null" {
		return fmt.Errorf("War Era %s returned null data", procedure)
	}
	// Populate the caller's destination, such as the country slice in getCountries.
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode War Era %s data: %w", procedure, err)
	}
	return nil
}
