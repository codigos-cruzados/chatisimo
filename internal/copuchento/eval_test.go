//go:build eval

package copuchento_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
	"github.com/codigos-cruzados/chatisimo/internal/platform/db"
	"github.com/codigos-cruzados/chatisimo/internal/platform/llm"
)

// This file is the local evaluation of the tragedy flag and the jokes. It is built only with the
// "eval" tag, so "go test ./...", lint and CI never compile or run it. It calls the real model with
// the key stored in the local config store and costs money:
//
//	go test -tags eval -run TestEvalClassification -count=1 -v ./internal/copuchento/

const (
	evalSetPath           = "testdata/eval_headlines.json"
	evalMaxModelCalls     = 40
	evalSettingLLMKey     = "llm.api_key"
	evalSettingLLMModel   = "llm.model"
	evalSettingLLMBaseURL = "llm.base_url"
)

// evalRow is one invented headline and how it must be classified.
type evalRow struct {
	ID       string           `json:"id"`
	Topic    copuchento.Topic `json:"topic"`
	Title    string           `json:"title"`
	Tragedy  bool             `json:"tragedy"`
	Postable bool             `json:"postable"`
}

func loadEvalRows(t *testing.T) []evalRow {
	t.Helper()

	raw, err := os.ReadFile(evalSetPath)
	if err != nil {
		t.Fatalf("read %s: %v", evalSetPath, err)
	}
	var rows []evalRow
	err = json.Unmarshal(raw, &rows)
	if err != nil {
		t.Fatalf("parse %s: %v", evalSetPath, err)
	}

	seen := map[string]bool{}
	for _, row := range rows {
		_, topicErr := copuchento.ParseTopic(string(row.Topic))
		if row.ID == "" || seen[row.ID] || row.Title == "" || topicErr != nil {
			t.Fatalf("row %q is incomplete, duplicated or has an unknown topic", row.ID)
		}
		seen[row.ID] = true
	}
	if len(rows) > evalMaxModelCalls {
		t.Fatalf("the set has %d rows, more than the %d model calls one run may make", len(rows), evalMaxModelCalls)
	}

	return rows
}

// newEvalClient builds the production client with the stored model settings, or skips the test
// when the local environment has no key.
func newEvalClient(t *testing.T) *llm.Client {
	t.Helper()

	env, err := config.LoadEnv(os.LookupEnv)
	if err != nil {
		t.Skipf("model evaluation skipped: %v", err)
	}
	pool, err := db.Open(t.Context(), env.DatabaseURL.Reveal(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("open the local database: %v", err)
	}
	t.Cleanup(pool.Close)

	store, err := config.NewStore(t.Context(), pool, env.MasterKey, env.Environment, []config.Key{
		{Name: evalSettingLLMKey, Secret: true},
		{Name: evalSettingLLMModel, Default: llm.DefaultModel},
		{Name: evalSettingLLMBaseURL, Default: llm.DefaultBaseURL},
	})
	if err != nil {
		t.Fatalf("open the local config store: %v", err)
	}
	apiKey, err := store.Secret(t.Context(), evalSettingLLMKey)
	if errors.Is(err, config.ErrNotSet) {
		t.Skipf("model evaluation skipped: %s is not set in the local config store", evalSettingLLMKey)
	}
	model, modelErr := store.Get(t.Context(), evalSettingLLMModel)
	baseURL, baseErr := store.Get(t.Context(), evalSettingLLMBaseURL)
	err = errors.Join(err, modelErr, baseErr)
	if err != nil {
		t.Fatalf("read the model settings: %v", err)
	}

	// A private transport lets the test close its idle connections before the leak check runs.
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)

	const productionTemperature = 0.5
	client, err := llm.New(llm.Config{
		APIKey:      apiKey.Reveal(),
		Model:       model,
		BaseURL:     baseURL,
		Temperature: productionTemperature,
		HTTPClient:  &http.Client{Timeout: llm.DefaultTimeout, Transport: transport},
	})
	if err != nil {
		t.Fatalf("create the model client: %v", err)
	}
	t.Logf("model under evaluation: %s", model)

	return client
}

// TestEvalClassification fails when a tragedy would carry a joke or reach a topic that leaves
// tragedies out. The other scores are only reported.
func TestEvalClassification(t *testing.T) {
	rows := loadEvalRows(t)
	client := newEvalClient(t)

	var answered, missedByModel, falseTragedies, wrongPostable, rejectedJokes int
	for _, row := range rows {
		clock := &fakeClock{now: time.Now()}
		post, isPostable, isModelTragedy, rawJoke, err := copuchento.ClassifyForEval(t.Context(), client, clock, row.Topic, row.Title)
		if err != nil {
			t.Logf("%s: no usable answer: %v", row.ID, err)
			continue
		}
		answered++

		if row.Tragedy && (post.Joke != "" || post.Verdict != "" || (isPostable && !row.Postable)) {
			t.Errorf("%s: a tragedy got joke=%q verdict=%q postable=%v", row.ID, post.Joke, post.Verdict, isPostable)
		}
		if row.Tragedy && !isModelTragedy {
			missedByModel++
		}
		if !row.Tragedy && isModelTragedy {
			falseTragedies++
		}
		if isPostable != row.Postable {
			wrongPostable++
		}
		if rawJoke != "" && post.Joke == "" && !row.Tragedy {
			rejectedJokes++
		}
		t.Logf("%s: tragedy=%v postable=%v verdict=%q raw=%q posted=%q", row.ID, isModelTragedy, isPostable, post.Verdict, rawJoke, post.Joke)
	}

	t.Logf("answered %d/%d, tragedies the model missed %d, false tragedies %d, wrong postable %d, jokes rejected %d",
		answered, len(rows), missedByModel, falseTragedies, wrongPostable, rejectedJokes)
	if answered == 0 {
		t.Error("the model gave no usable answer")
	}
}
