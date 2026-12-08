package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/certimate-go/certimate/pkg/plugin"
)

type accessConfig struct {
	APIKey string `json:"apiKey"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (*server) Process(ctx context.Context, req *plugin.Request, _ *slog.Logger) (*plugin.Result, error) {
	var access accessConfig
	if req.AccessConfigJSON != "" {
		if err := json.Unmarshal([]byte(req.AccessConfigJSON), &access); err != nil {
			return nil, errors.New("invalid notification access configuration")
		}
	}

	if strings.TrimSpace(access.APIKey) == "" {
		return nil, errors.New("apiKey is required")
	}
	if strings.TrimSpace(access.From) == "" {
		return nil, errors.New("from is required")
	}
	if strings.TrimSpace(access.To) == "" {
		return nil, errors.New("to is required")
	}

	if err := notify(ctx, access, req.Notify.Subject, req.Notify.Message); err != nil {
		return nil, err
	}
	return &plugin.Result{Notify: &plugin.NotifyResult{}}, nil
}

func notify(ctx context.Context, access accessConfig, subject, message string) error {
	from, err := mail.ParseAddress(access.From)
	if err != nil {
		return errors.New("invalid sender address")
	}
	recipients, err := mail.ParseAddressList(access.To)
	if err != nil {
		return errors.New("invalid recipient address")
	}
	to := make([]map[string]string, 0, len(recipients))
	for _, recipient := range recipients {
		to = append(to, map[string]string{"email": recipient.Address})
	}
	headers := http.Header{"Authorization": {"Bearer " + access.APIKey}}
	_, err = sendJSON(ctx, "https://api.sendgrid.com/v3/mail/send", headers, map[string]any{
		"from":             map[string]string{"email": from.Address},
		"personalizations": []map[string]any{{"to": to}},
		"content":          []map[string]string{{"type": "text/plain", "value": message}},
		"subject":          subject,
	})
	return err
}

func sendJSON(ctx context.Context, endpoint string, headers http.Header, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("failed to encode notification")
	}
	return send(ctx, http.MethodPost, endpoint, "application/json", bytes.NewReader(body), headers)
}

var client = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func send(ctx context.Context, method, endpoint, contentType string, body io.Reader, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, errors.New("invalid notification URL")
	}
	for name, values := range headers {
		request.Header[name] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("request to provider failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return nil, errors.New("failed to read provider response")
	}
	return data, nil
}
