package subscriptions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"raidhub/lib/dto"
	"raidhub/lib/env"
	"raidhub/lib/messaging/messages"
	"raidhub/lib/messaging/processing"
)

func TestPostSubscriptionInstanceJSONDirectSendsPartnerKey(t *testing.T) {
	restore := setDeliverySecrets(t, "partner-secret", "", "")
	defer restore()

	var got capturedCallback
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = captureCallback(t, r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	if err := postSubscriptionInstanceJSON(context.Background(), server.URL, sampleInstance()); err != nil {
		t.Fatalf("direct delivery: %v", err)
	}
	if got.partnerKey != "partner-secret" {
		t.Fatalf("X-RaidHub-Key = %q, want partner-secret", got.partnerKey)
	}
	if got.authorization != "" {
		t.Fatalf("direct delivery sent Authorization %q", got.authorization)
	}
	if got.destination != "" {
		t.Fatalf("direct delivery sent X-RaidHub-Destination %q", got.destination)
	}
}

func TestPostSubscriptionInstanceJSONRelaySendsSeparateSecrets(t *testing.T) {
	var got capturedCallback
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = captureCallback(t, r)
		w.WriteHeader(http.StatusOK)
	}))
	defer relay.Close()

	restore := setDeliverySecrets(t, "partner-secret", relay.URL, "relay-secret")
	defer restore()

	partnerURL := "https://partner.example/hook"
	if err := postSubscriptionInstanceJSON(context.Background(), partnerURL, sampleInstance()); err != nil {
		t.Fatalf("relay delivery: %v", err)
	}
	if got.authorization != "Bearer relay-secret" {
		t.Fatalf("Authorization = %q, want Bearer relay-secret", got.authorization)
	}
	if got.partnerKey != "partner-secret" {
		t.Fatalf("X-RaidHub-Key = %q, want partner-secret", got.partnerKey)
	}
	if got.destination != partnerURL {
		t.Fatalf("X-RaidHub-Destination = %q, want %q", got.destination, partnerURL)
	}
	if got.authorization == "Bearer partner-secret" {
		t.Fatal("relay Authorization used the partner secret")
	}
}

func TestSendSubscriptionDeliveryRelayHeaders(t *testing.T) {
	var got capturedCallback
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = captureCallback(t, r)
		w.WriteHeader(http.StatusOK)
	}))
	defer relay.Close()

	restore := setDeliverySecrets(t, "partner-secret", relay.URL, "relay-secret")
	defer restore()

	inst := sampleInstance()
	err := SendSubscriptionDelivery(context.Background(), messages.SubscriptionDeliveryMessage{
		ChannelType: messages.DeliveryChannelHttpCallback,
		WebhookURL:  "https://partner.example/hook",
		Instance:    inst,
	})
	if err != nil {
		t.Fatalf("SendSubscriptionDelivery: %v", err)
	}
	if got.authorization != "Bearer relay-secret" {
		t.Fatalf("Authorization = %q, want Bearer relay-secret", got.authorization)
	}
	if got.partnerKey != "partner-secret" {
		t.Fatalf("X-RaidHub-Key = %q, want partner-secret", got.partnerKey)
	}
}

func TestPostSubscriptionInstanceJSONMissingSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected POST to %s", r.URL)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	tests := []struct {
		name          string
		partnerSecret string
		relayURL      string
		relaySecret   string
		wantSubstring string
	}{
		{
			name:          "empty partner secret",
			partnerSecret: "",
			wantSubstring: "SUBSCRIPTION_HTTP_WEBHOOK_SECRET",
		},
		{
			name:          "whitespace partner secret",
			partnerSecret: "   ",
			wantSubstring: "SUBSCRIPTION_HTTP_WEBHOOK_SECRET",
		},
		{
			name:          "relay enabled with empty relay secret",
			partnerSecret: "partner-secret",
			relayURL:      server.URL,
			relaySecret:   "",
			wantSubstring: "SUBSCRIPTION_WEBHOOK_RELAY_SECRET",
		},
		{
			name:          "relay enabled with whitespace relay secret",
			partnerSecret: "partner-secret",
			relayURL:      server.URL,
			relaySecret:   " \t",
			wantSubstring: "SUBSCRIPTION_WEBHOOK_RELAY_SECRET",
		},
		{
			name:          "relay enabled with empty partner secret",
			partnerSecret: "",
			relayURL:      server.URL,
			relaySecret:   "relay-secret",
			wantSubstring: "SUBSCRIPTION_HTTP_WEBHOOK_SECRET",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restore := setDeliverySecrets(t, tt.partnerSecret, tt.relayURL, tt.relaySecret)
			defer restore()

			err := postSubscriptionInstanceJSON(context.Background(), server.URL, sampleInstance())
			if err == nil {
				t.Fatal("expected error")
			}
			if !processing.IsUnretryableError(err) {
				t.Fatalf("error %v is retryable", err)
			}
			if !strings.Contains(err.Error(), tt.wantSubstring) {
				t.Fatalf("error %q does not mention %s", err.Error(), tt.wantSubstring)
			}
		})
	}
}

func TestPostSubscriptionInstanceJSONDirectIgnoresEmptyRelaySecret(t *testing.T) {
	restore := setDeliverySecrets(t, "partner-secret", "", "")
	defer restore()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get(HTTPCallbackSecretHeader); got != "partner-secret" {
			t.Errorf("X-RaidHub-Key = %q, want partner-secret", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if err := postSubscriptionInstanceJSON(context.Background(), server.URL, sampleInstance()); err != nil {
		t.Fatalf("direct delivery with empty relay secret: %v", err)
	}
}

type capturedCallback struct {
	authorization string
	partnerKey    string
	destination   string
}

func captureCallback(t *testing.T, r *http.Request) capturedCallback {
	t.Helper()
	if r.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", r.Method)
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read body: %v", err)
	}
	var inst dto.Instance
	if err := json.Unmarshal(body, &inst); err != nil {
		t.Errorf("decode body: %v", err)
	}
	if inst.InstanceId != 42 {
		t.Errorf("instanceId = %d, want 42", inst.InstanceId)
	}
	return capturedCallback{
		authorization: r.Header.Get("Authorization"),
		partnerKey:    r.Header.Get(HTTPCallbackSecretHeader),
		destination:   r.Header.Get(HTTPDestinationHeader),
	}
}

func setDeliverySecrets(t *testing.T, partnerSecret, relayURL, relaySecret string) func() {
	t.Helper()
	prevPartner := env.SubscriptionHTTPWebhookSecret
	prevRelayURL := env.SubscriptionWebhookRelayURL
	prevRelaySecret := env.SubscriptionWebhookRelaySecret
	env.SubscriptionHTTPWebhookSecret = partnerSecret
	env.SubscriptionWebhookRelayURL = relayURL
	env.SubscriptionWebhookRelaySecret = relaySecret
	return func() {
		env.SubscriptionHTTPWebhookSecret = prevPartner
		env.SubscriptionWebhookRelayURL = prevRelayURL
		env.SubscriptionWebhookRelaySecret = prevRelaySecret
	}
}

func sampleInstance() *dto.Instance {
	return &dto.Instance{InstanceId: 42, Completed: true}
}
