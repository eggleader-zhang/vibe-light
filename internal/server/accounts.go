package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"home-hub-cloud/internal/outbound"
	"home-hub-cloud/internal/store"
	"home-hub-cloud/internal/usage"
	"home-hub-cloud/internal/usage/providers"
	"home-hub-cloud/internal/usage/quota"

	"github.com/google/uuid"
)

var (
	errAccount   = errors.New("账号标识、名称、授权方式或凭据无效")
	errWorkspace = errors.New("请为目标工作区重新发起 OpenCode 授权")
)

type accountView struct {
	store.Account
	ProxyURL      string      `json:"proxyUrl"`
	HasCredential bool        `json:"hasCredential"`
	State         store.State `json:"state"`
}

func toAccountView(record store.Record) accountView {
	state := record.State
	if state.Status == "" {
		state.Status = quota.AuthRequired
		if record.HasCredential {
			state.Status = quota.Stale
		}
	}
	return accountView{record.Account, outbound.RedactProxy(record.ProxyURL), record.HasCredential, state}
}

func accountsView(records []store.Record) []accountView {
	items := make([]accountView, 0, len(records))
	for _, record := range records {
		items = append(items, toAccountView(record))
	}
	return items
}

type accountPatch struct {
	DisplayName     *string         `json:"displayName"`
	AuthMode        *string         `json:"authMode"`
	Enabled         *bool           `json:"enabled"`
	SortOrder       *int64          `json:"sortOrder"`
	ProxyMode       *string         `json:"proxyMode"`
	ProxyURL        *string         `json:"proxyUrl"`
	OrgID           *string         `json:"orgId"`
	OrgName         *string         `json:"orgName"`
	Token           *string         `json:"token"`
	APIKey          *string         `json:"apiKey"`
	Region          *string         `json:"region"`
	Credential      json.RawMessage `json:"credential"`
	ClearCredential bool            `json:"clearCredential"`
}

func (s *Server) accounts(w http.ResponseWriter, r *http.Request) {
	records, err := s.repo.Accounts(r.Context())
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, http.StatusOK, map[string]any{"accounts": accountsView(records)})
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerId"`
		accountPatch
	}
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	driver := s.usage.Provider(input.ProviderID)
	if driver == nil {
		sendFailure(w, errAccount)
		return
	}
	if input.ID == "" {
		input.ID = uuid.NewString()
	}
	if !validID(input.ID) {
		sendFailure(w, errAccount)
		return
	}
	descriptor := driver.Descriptor()
	account := store.Account{ID: input.ID, ProviderID: descriptor.ID, AuthMode: descriptor.DefaultMode,
		DisplayName: descriptor.Name, Enabled: true, ProxyMode: outbound.Inherit}
	data, err := patchAccount(&account, descriptor, input.accountPatch, providers.Credentials{})
	if err == nil {
		defer clear(data)
		err = s.usage.WithAccount(r.Context(), account.ID, func() error {
			return s.repo.CreateAccount(r.Context(), account, data)
		})
	}
	if err != nil {
		sendFailure(w, err)
		return
	}
	s.respondAccount(w, r, account.ID, http.StatusCreated)
}

func (s *Server) patchAccount(w http.ResponseWriter, r *http.Request) {
	var input accountPatch
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	err := s.usage.WithAccount(ctx, id, func() error {
		record, err := s.repo.Account(ctx, id)
		if err != nil {
			return err
		}
		driver := s.usage.Provider(record.ProviderID)
		if driver == nil {
			return errAccount
		}
		var previous providers.Credentials
		if record.HasCredential && (input.OrgID != nil || input.Region != nil || record.ProviderID == providers.Kimi) {
			data, err := s.repo.Credential(ctx, id)
			if err != nil {
				return err
			}
			defer clear(data)
			if json.Unmarshal(data, &previous) != nil {
				return store.ErrStorage
			}
		}
		data, err := patchAccount(&record.Account, driver.Descriptor(), input, previous)
		if err != nil {
			return err
		}
		defer clear(data)
		if err := s.repo.UpdateAccount(ctx, record.Account, data); err != nil {
			return err
		}
		if data != nil {
			s.usage.ForgetPending(id)
		}
		return nil
	})
	if err != nil {
		sendFailure(w, err)
		return
	}
	s.respondAccount(w, r, id, http.StatusOK)
}

func (s *Server) respondAccount(w http.ResponseWriter, r *http.Request, id string, status int) {
	if err := s.rebuild(r.Context()); err != nil {
		sendFailure(w, err)
		return
	}
	record, err := s.repo.Account(r.Context(), id)
	if err != nil {
		sendFailure(w, err)
		return
	}
	send(w, status, toAccountView(record))
}

func patchAccount(a *store.Account, descriptor providers.Descriptor, p accountPatch, previous providers.Credentials) ([]byte, error) {
	if p.DisplayName != nil {
		a.DisplayName = strings.TrimSpace(*p.DisplayName)
		if a.DisplayName == "" || len(a.DisplayName) > 256 {
			return nil, errAccount
		}
	}
	if p.Enabled != nil {
		a.Enabled = *p.Enabled
	}
	if p.SortOrder != nil {
		a.SortOrder = *p.SortOrder
	}
	if p.ProxyMode != nil {
		a.ProxyMode = *p.ProxyMode
		if a.ProxyMode == "" {
			return nil, outbound.ErrProxy
		}
	}
	if p.ProxyURL != nil {
		a.ProxyURL = strings.TrimSpace(*p.ProxyURL)
	}
	if err := usage.ValidateProxy(a.ProxyMode, a.ProxyURL); err != nil {
		return nil, err
	}
	priorMode := a.AuthMode
	credential, region, replace, err := manualInput(p, previous.Region)
	if err != nil {
		return nil, err
	}
	if p.AuthMode != nil {
		a.AuthMode = normalizeMode(*p.AuthMode)
	} else if credential != "" {
		a.AuthMode = providers.TokenMode
	}
	oauth := descriptor.DefaultMode == providers.OAuthMode
	if (a.AuthMode != providers.TokenMode && a.AuthMode != providers.OAuthMode) ||
		(a.AuthMode == providers.TokenMode && !descriptor.Token) ||
		(a.AuthMode == providers.OAuthMode && (!oauth || credential != "")) {
		return nil, errAccount
	}
	if region != "" && a.ProviderID != providers.Kimi {
		return nil, errAccount
	}
	if err := patchWorkspace(a, p, previous, replace); err != nil {
		return nil, err
	}
	if !replace && p.Region != nil {
		if a.AuthMode != providers.TokenMode || previous.Token == "" {
			return nil, errAccount
		}
		credential, replace = previous.Token, true
	}
	if credential != "" {
		return json.Marshal(providers.Credentials{Token: credential, Region: region})
	}
	if replace || priorMode != a.AuthMode {
		return []byte{}, nil
	}
	return nil, nil
}

func manualInput(p accountPatch, previousRegion string) (string, string, bool, error) {
	region := ""
	var token *string
	for _, value := range []*string{p.Token, p.APIKey} {
		if value != nil {
			if token != nil {
				return "", "", false, errAccount
			}
			token = value
		}
	}
	clearValue := p.ClearCredential
	if p.Credential != nil {
		if token != nil || clearValue {
			return "", "", false, errAccount
		}
		switch {
		case bytes.Equal(p.Credential, []byte("null")):
			clearValue = true
		case len(p.Credential) > 0 && p.Credential[0] == '"':
			if json.Unmarshal(p.Credential, &token) != nil {
				return "", "", false, errAccount
			}
		default:
			var input struct {
				Token  *string `json:"token"`
				APIKey *string `json:"apiKey"`
				Region *string `json:"region"`
			}
			decoder := json.NewDecoder(bytes.NewReader(p.Credential))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&input) != nil || (input.Token == nil) == (input.APIKey == nil) {
				return "", "", false, errAccount
			}
			token = input.Token
			if input.APIKey != nil {
				token = input.APIKey
			}
			if input.Region != nil {
				if p.Region != nil {
					return "", "", false, errAccount
				}
				p.Region = input.Region
			}
		}
	}
	if p.Region != nil {
		var ok bool
		region, ok = providers.NormalizeRegion(*p.Region)
		if !ok {
			return "", "", false, errAccount
		}
	} else if token != nil {
		region = previousRegion
	}
	if token == nil {
		return "", region, clearValue, nil
	}
	value := strings.TrimSpace(*token)
	if clearValue || !providers.ValidateManual(value) {
		return "", "", false, errAccount
	}
	return value, region, true, nil
}

func normalizeMode(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "token", "api_key":
		return providers.TokenMode
	case "oauth", "oauth_device_flow", "device_code":
		return providers.OAuthMode
	default:
		return ""
	}
}

func patchWorkspace(a *store.Account, p accountPatch, previous providers.Credentials, replace bool) error {
	if p.OrgID != nil || p.OrgName != nil {
		if a.ProviderID != providers.OpenCode {
			return errAccount
		}
		if p.OrgID != nil {
			if *p.OrgID != "" && !providers.ValidOrgID(*p.OrgID) {
				return errAccount
			}
			if !replace && previous.OrgID != "" && *p.OrgID != previous.OrgID {
				return errWorkspace
			}
			if a.OrgID != *p.OrgID {
				a.OrgName = ""
			}
			a.OrgID = *p.OrgID
		}
		if p.OrgName != nil {
			a.OrgName = strings.TrimSpace(*p.OrgName)
			if len(a.OrgName) > 256 {
				return errAccount
			}
		}
	}
	if a.AuthMode != providers.OAuthMode {
		a.OrgID, a.OrgName = "", ""
	}
	return nil
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("id"), r.Context()
	err := s.usage.WithAccount(ctx, id, func() error {
		if err := s.repo.DeleteAccount(ctx, id); err != nil {
			return err
		}
		s.usage.ForgetPending(id)
		return nil
	})
	if err == nil {
		err = s.rebuild(ctx)
	}
	if err != nil {
		sendFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reorder(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AccountIDs []string      `json:"accountIds"`
		Order      []store.Order `json:"order"`
	}
	if err := read(w, r, &input, false); err != nil {
		sendFailure(w, err)
		return
	}
	if len(input.AccountIDs) > 0 && len(input.Order) == 0 {
		for index, id := range input.AccountIDs {
			input.Order = append(input.Order, store.Order{AccountID: id, SortOrder: int64(index)})
		}
	} else if len(input.AccountIDs) > 0 || len(input.Order) == 0 {
		sendFailure(w, errAccount)
		return
	}
	ids := make([]string, 0, len(input.Order))
	seen := make(map[string]bool)
	for _, row := range input.Order {
		id := row.AccountID
		if !validID(id) || seen[id] {
			sendFailure(w, errAccount)
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	err := s.usage.WithAccounts(r.Context(), ids, func() error { return s.repo.Reorder(r.Context(), input.Order) })
	if err == nil {
		err = s.rebuild(r.Context())
	}
	if err != nil {
		sendFailure(w, err)
		return
	}
	s.accounts(w, r)
}
