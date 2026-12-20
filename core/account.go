package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"

	"github.com/agnosto/fansly-scraper/auth"
	"github.com/agnosto/fansly-scraper/config"
	"github.com/agnosto/fansly-scraper/headers"
	"github.com/agnosto/fansly-scraper/logger"
)

// fanslyIDPattern matches Fansly account IDs: numeric snowflake-style IDs,
// typically 17-20 digits long.
var fanslyIDPattern = regexp.MustCompile(`^\d{15,25}$`)

// IsFanslyID reports whether s looks like a Fansly account ID rather than a
// username. Fansly IDs are numeric snowflake values; usernames always contain
// at least one letter, underscore, or other non-digit character.
func IsFanslyID(s string) bool {
	return fanslyIDPattern.MatchString(s)
}

type AccountInfo struct {
	Welcome        string
	FollowedModels []auth.FollowedModel
}

func FetchAccountInfo(configPath string) (AccountInfo, error) {
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("error loading config: %v", err)
	}

	// Create FanslyHeaders instance
	fanslyHeaders, err := headers.NewFanslyHeaders(cfg)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("error creating headers: %v", err)
	}

	accountInfo, err := auth.Login(fanslyHeaders)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("error logging in: %v", err)
	}

	welcome := fmt.Sprintf("Welcome %s | %s", accountInfo.DisplayName, accountInfo.Username)

	// Log that we're starting to fetch followed accounts
	logger.Logger.Printf("Fetching followed accounts for %s. This may take a while if you follow many accounts...", accountInfo.Username)

	followedModels, err := auth.GetFollowedUsers(accountInfo.ID, fanslyHeaders)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("error getting followed models: %v", err)
	}

	logger.Logger.Printf("Successfully fetched %d followed accounts", len(followedModels))

	return AccountInfo{
		Welcome:        welcome,
		FollowedModels: followedModels,
	}, nil
}

//func EditConfig(configPath string) () {}

type AccountResponse struct {
	Success  bool `json:"success"`
	Response []struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"response"`
}

func GetModelIDFromUsername(username string) (string, error) {
	cfg, err := config.LoadConfig(config.GetConfigPath())
	if err != nil {
		return "", fmt.Errorf("failed to load config: %v", err)
	}

	// Create FanslyHeaders instance
	fanslyHeaders, err := headers.NewFanslyHeaders(cfg)
	if err != nil {
		return "", fmt.Errorf("error creating headers: %v", err)
	}

	AccountURL := fmt.Sprintf("https://apiv3.fansly.com/api/v1/account?usernames=%s&ngsw-bypass=true", username)
	client := &http.Client{}
	req, err := http.NewRequest("GET", AccountURL, nil)
	if err != nil {
		return "", err
	}

	// Use the headers package to add headers
	fanslyHeaders.AddHeadersToRequest(req, true)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request failed with status code %d", resp.StatusCode)
	}

	var accountResponse AccountResponse
	if err := json.NewDecoder(resp.Body).Decode(&accountResponse); err != nil {
		return "", fmt.Errorf("failed to decode response: %v", err)
	}

	if len(accountResponse.Response) == 0 {
		return "", fmt.Errorf("no account found for username %s", username)
	}

	return accountResponse.Response[0].ID, nil
}

// GetUsernameFromID attempts to resolve a username for a given Fansly account
// ID by querying the API. Returns an empty string if the account cannot be
// found (e.g. deleted or deactivated accounts).
func GetUsernameFromID(accountID string, fanslyHeaders *headers.FanslyHeaders) (string, error) {
	url := fmt.Sprintf("https://apiv3.fansly.com/api/v1/account?ids=%s&ngsw-bypass=true", accountID)
	client := &http.Client{}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", err
	}

	fanslyHeaders.AddHeadersToRequest(req, true)

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request failed with status code %d", resp.StatusCode)
	}

	var accountResponse AccountResponse
	if err := json.NewDecoder(resp.Body).Decode(&accountResponse); err != nil {
		return "", fmt.Errorf("failed to decode response: %v", err)
	}

	if len(accountResponse.Response) == 0 {
		return "", nil // Account not found (deleted/deactivated) - not an error
	}

	return accountResponse.Response[0].Username, nil
}

// ResolvedAccount holds the result of resolving a user-supplied identifier
// (username or account ID) into the values needed for downloading.
type ResolvedAccount struct {
	ID       string // Fansly account ID, always non-empty on success
	Username string // Username for folder naming; falls back to ID if unresolvable
}

// ResolveAccount takes a user-supplied value that may be either a username or
// a Fansly account ID and returns the account ID plus a display name suitable
// for folder naming.
//
// If the input looks like a Fansly ID (numeric), it is used directly without
// an API lookup, which allows accessing deleted/deactivated accounts that no
// longer resolve via username. The username is then best-effort resolved for
// folder naming, falling back to the ID itself.
func ResolveAccount(input string, fanslyHeaders *headers.FanslyHeaders) (ResolvedAccount, error) {
	if IsFanslyID(input) {
		logger.Logger.Printf("[INFO] Input %q looks like a Fansly account ID, using it directly", input)
		username, err := GetUsernameFromID(input, fanslyHeaders)
		if err != nil {
			logger.Logger.Printf("[WARN] Could not resolve username for ID %s: %v", input, err)
		}
		if username == "" {
			logger.Logger.Printf("[INFO] No username found for ID %s (account may be deleted), using ID as folder name", input)
			username = input
		}
		return ResolvedAccount{ID: input, Username: username}, nil
	}

	modelID, err := GetModelIDFromUsername(input)
	if err != nil {
		return ResolvedAccount{}, err
	}
	return ResolvedAccount{ID: modelID, Username: input}, nil
}
