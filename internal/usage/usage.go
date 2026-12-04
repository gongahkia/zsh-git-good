package usage

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gongahkia/zsh-git-good/internal/control"
	"github.com/gongahkia/zsh-git-good/internal/edit"
	"github.com/gongahkia/zsh-git-good/internal/provider"
)

const MonthFormat = "2006-01"
const maxRows = 8192

type Rate struct {
	Input       float64  `json:"input_per_million"`
	Output      float64  `json:"output_per_million"`
	CachedInput *float64 `json:"cached_input_per_million,omitempty"`
	CacheWrite  *float64 `json:"cache_write_per_million,omitempty"`
}

type Row struct {
	Month      string `json:"month_utc"`
	Repository string `json:"repository_id"`
	Label      string `json:"repository_label"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Totals
}

type Totals struct {
	Attempts         int64   `json:"attempts"`
	WithoutTokenData int64   `json:"attempts_without_token_data"`
	Unpriced         int64   `json:"unpriced_attempts"`
	EstimatedUSD     float64 `json:"estimated_usd"`
	provider.TokenUsage
}

type Report struct {
	Rows  []Row  `json:"rows"`
	Total Totals `json:"total"`
}

type state struct {
	Schema int             `json:"schema"`
	Rows   map[string]Row  `json:"rows"`
	Rates  map[string]Rate `json:"rates"`
}

func Path(dataDir string) string { return filepath.Join(dataDir, "usage.json") }

func decode(data []byte) (state, error) {
	value := state{Schema: 1, Rows: map[string]Row{}, Rates: map[string]Rate{}}
	if len(data) != 0 {
		if err := json.Unmarshal(data, &value); err != nil {
			return state{}, err
		}
	}
	if value.Schema != 1 || value.Rows == nil || value.Rates == nil || len(value.Rows) > maxRows || len(value.Rates) > 256 {
		return state{}, errors.New("invalid usage ledger")
	}
	for _, row := range value.Rows {
		if !control.ValidID(row.Repository) || !validModel(row.Model) ||
			(row.Provider != "ollama" && !provider.IsCloud(row.Provider)) ||
			row.WithoutTokenData < 0 || row.Attempts < row.WithoutTokenData {
			return state{}, errors.New("invalid usage entry")
		}
	}
	return value, nil
}

func update(path string, change func(*state) error) error {
	return edit.UpdatePrivate(path, func(data []byte) ([]byte, error) {
		value, err := decode(data)
		if err != nil {
			return nil, err
		}
		if err := change(&value); err != nil {
			return nil, err
		}
		return json.Marshal(value)
	})
}

func validModel(model string) bool {
	if model == "" || len(model) > 160 {
		return false
	}
	for _, char := range model {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("._:/-+", char)) {
			return false
		}
	}
	return true
}

func Record(path, repo, label string, meta provider.Metadata, tokens *provider.TokenUsage, now time.Time) error {
	if !control.ValidID(repo) || (meta.Name != "ollama" && !provider.IsCloud(meta.Name)) {
		return errors.New("invalid usage scope or provider")
	}
	if !validModel(meta.Model) {
		meta.Model = "unknown"
	}
	if len(label) > 120 {
		label = label[:120]
	}
	now = now.UTC()
	month, cutoff := now.Format(MonthFormat), now.AddDate(0, -11, 1-now.Day()).Format(MonthFormat)
	key := strings.Join([]string{month, repo, meta.Name, meta.Model}, "\x00")
	return update(path, func(value *state) error {
		for id, row := range value.Rows {
			if row.Month < cutoff {
				delete(value.Rows, id)
			}
		}
		row, exists := value.Rows[key]
		if !exists {
			if len(value.Rows) == maxRows {
				return errors.New("usage ledger capacity reached")
			}
			row = Row{Month: month, Repository: repo, Provider: meta.Name, Model: meta.Model}
		}
		row.Label = label
		row.Attempts++
		if validTokens(tokens) {
			row.addTokens(*tokens)
		} else {
			row.WithoutTokenData++
		}
		value.Rows[key] = row
		return nil
	})
}

func validTokens(tokens *provider.TokenUsage) bool {
	if tokens == nil {
		return false
	}
	for _, count := range []int64{tokens.Input, tokens.Output, tokens.CachedInput, tokens.CacheWrite} {
		if count < 0 || count > 100_000_000 {
			return false
		}
	}
	return true
}

func (total *Totals) addTokens(tokens provider.TokenUsage) {
	total.Input += tokens.Input
	total.Output += tokens.Output
	total.CachedInput += tokens.CachedInput
	total.CacheWrite += tokens.CacheWrite
}

func SetRate(path, backend, model string, rate Rate) error {
	if !provider.IsCloud(backend) || !validModel(model) || model == "unknown" {
		return errors.New("a remote provider and explicit model identifier are required")
	}
	for _, amount := range []*float64{&rate.Input, &rate.Output, rate.CachedInput, rate.CacheWrite} {
		if amount != nil && (math.IsNaN(*amount) || *amount < 0 || *amount > 1_000_000) {
			return errors.New("invalid USD per million tokens rate")
		}
	}
	return update(path, func(value *state) error {
		key := backend + "\x00" + model
		if _, exists := value.Rates[key]; !exists && len(value.Rates) == 256 {
			return errors.New("usage rate capacity reached")
		}
		value.Rates[key] = rate
		return nil
	})
}

func Read(path, month, repository string) (Report, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Report{Rows: []Row{}}, nil
	}
	if err != nil {
		return Report{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return Report{}, errors.New("usage ledger must be a private regular file")
	}
	data, err := edit.Read(path)
	if err != nil {
		return Report{}, err
	}
	value, err := decode(data.Data)
	if err != nil {
		return Report{}, err
	}
	report := Report{Rows: []Row{}}
	for _, row := range value.Rows {
		if (month != "" && row.Month != month) || (repository != "" && row.Repository != repository) {
			continue
		}
		if row.Provider != "ollama" {
			rate, priced := value.Rates[row.Provider+"\x00"+row.Model]
			row.Unpriced = row.Attempts
			if priced && (row.CachedInput == 0 || rate.CachedInput != nil) && (row.CacheWrite == 0 || rate.CacheWrite != nil) {
				row.Unpriced = row.WithoutTokenData
				cost := float64(row.Input)*rate.Input + float64(row.Output)*rate.Output
				if rate.CachedInput != nil {
					cost += float64(row.CachedInput) * *rate.CachedInput
				}
				if rate.CacheWrite != nil {
					cost += float64(row.CacheWrite) * *rate.CacheWrite
				}
				row.EstimatedUSD = cost / 1_000_000
			}
		}
		report.Rows = append(report.Rows, row)
		report.Total.Attempts += row.Attempts
		report.Total.WithoutTokenData += row.WithoutTokenData
		report.Total.Unpriced += row.Unpriced
		report.Total.EstimatedUSD += row.EstimatedUSD
		report.Total.addTokens(row.TokenUsage)
	}
	sort.Slice(report.Rows, func(i, j int) bool {
		left, right := report.Rows[i], report.Rows[j]
		return strings.Join([]string{left.Month, left.Label, left.Repository, left.Provider, left.Model}, "\x00") <
			strings.Join([]string{right.Month, right.Label, right.Repository, right.Provider, right.Model}, "\x00")
	})
	return report, nil
}
