package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

const (
	responseLimit             = 32 << 20
	unexpectedResponseMessage = "Breeze returned an unexpected response"
)

var (
	subdomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	keyPattern       = regexp.MustCompile(`^[!-~]{1,512}$`)
)

type breezeAPI struct {
	subdomain   string
	key         string
	allowWrites bool
	client      *http.Client
	next        time.Time
}

func newBreezeAPI(subdomain, key string, allowWrites bool) *breezeAPI {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	return &breezeAPI{subdomain: subdomain, key: key, allowWrites: allowWrites, client: &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (api *breezeAPI) execute(ctx context.Context, req request) (json.RawMessage, error) {
	target, err := route(req, api.allowWrites)
	if err != nil {
		return nil, err
	}
	if delay := time.Until(api.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	api.next = time.Now().Add(3500 * time.Millisecond)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+api.subdomain+".breezechms.com"+target, nil)
	if err != nil {
		return nil, errors.New("could not construct the Breeze request")
	}
	httpReq.Header.Set("Api-Key", api.key)
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", cliName+"/1")
	res, err := api.client.Do(httpReq)
	if err != nil {
		return nil, errors.New("could not complete the HTTPS request to Breeze")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("Breeze rejected authorization (HTTP %d). Check the subdomain and key", res.StatusCode)
	case res.StatusCode == http.StatusTooManyRequests:
		api.next = time.Now().Add(time.Minute)
		return nil, errors.New("Breeze rate limit reached (HTTP 429). Wait at least a minute before retrying")
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return nil, fmt.Errorf("Breeze returned a redirect (HTTP %d). Check the subdomain", res.StatusCode)
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("Breeze returned HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		return nil, errors.New("could not read the Breeze response")
	}
	if len(data) > responseLimit {
		return nil, errors.New("Breeze response exceeded the size limit. Narrow the query")
	}
	return api.response(req.Command, data)
}

func (api *breezeAPI) response(command string, data []byte) (json.RawMessage, error) {
	var document any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !json.Valid(data) || decoder.Decode(&document) != nil {
		return nil, errors.New("Breeze returned an invalid JSON response")
	}
	normalized, err := json.Marshal(document)
	if err != nil {
		return nil, errors.New("Breeze returned an invalid JSON response")
	}
	encodedKey, _ := json.Marshal(api.key)
	if bytes.Contains(normalized, encodedKey[1:len(encodedKey)-1]) {
		return nil, errors.New("Breeze returned a response containing authentication data")
	}
	switch value := document.(type) {
	case map[string]any:
		if value["error"] != nil || value["success"] == false {
			return nil, errors.New("Breeze returned an unsuccessful response")
		}
		if command == "account" || command == "check" {
			if value["subdomain"] != api.subdomain {
				return nil, errors.New("Breeze did not confirm the expected account")
			}
			if command == "check" {
				return json.RawMessage(`{"connected":true}`), nil
			}
		}
	case []any:
		if command == "account" || command == "check" {
			return nil, errors.New("Breeze did not confirm the expected account")
		}
		if command == "calendars" {
			for _, item := range value {
				if calendar, ok := item.(map[string]any); ok {
					delete(calendar, "address")
					delete(calendar, "embed_key")
				}
			}
			return json.Marshal(value)
		}
	case bool:
		if _, write := writes[command]; !write {
			return nil, errors.New(unexpectedResponseMessage)
		}
		if !value {
			return nil, errors.New("Breeze returned an unsuccessful response")
		}
	default:
		return nil, errors.New(unexpectedResponseMessage)
	}
	return normalized, nil
}
