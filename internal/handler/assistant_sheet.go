package handler

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strings"

	"kuldeep/internal/i18n"
	"kuldeep/internal/views"
)

const activeSheetKey = "assistant_active_sheet"
const sheetLimit = 1 << 20

type assistantRow struct {
	CC, BCC                                      []*mail.Address
	Email, Sender, Name, Subject, Body, Group    string
	SendSelected                                 bool
	AccountID, DraftID, MessageID, State, Detail string
}
type assistantSheet struct {
	Name     string
	Rows     []assistantRow
	Receipts map[string][]int
	Job      *sheetJob
}
type sheetJob struct {
	Mode      string
	Brief     string
	Indexes   []int
	Cursor    int
	Assign    bool
	RequestID string
	Pause     string
}
type sheetRecord struct {
	assistantSheet
	key, original string
}

func (h *Handler) readSheet(ctx context.Context, owner, id string) (sheetRecord, error) {
	rec := sheetRecord{key: "assistant_sheet_" + id}
	raw, err := h.db.GetSetting(ctx, owner, rec.key)
	rec.original = raw
	if raw != "" && err == nil {
		err = json.Unmarshal([]byte(raw), &rec.assistantSheet)
	}
	return rec, err
}

// Each claim reaches SQLite before a provider call. Another worker or a replay
// holding an older snapshot cannot claim that row a second time.
func (h *Handler) saveSheet(ctx context.Context, owner string, r *sheetRecord) error {
	raw, err := json.Marshal(r.assistantSheet)
	if err != nil {
		return err
	}
	res, err := h.db.Write().ExecContext(ctx, `INSERT INTO app_settings(user_id,key,value,updated_at) VALUES(?,?,?,CURRENT_TIMESTAMP) ON CONFLICT(user_id,key) DO UPDATE SET value=excluded.value,updated_at=CURRENT_TIMESTAMP WHERE app_settings.value=?`, owner, r.key, string(raw), r.original)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("Sheet changed. Reopen it to see the current rows.")
	}
	r.original = string(raw)
	return nil
}
func parseAssistantCSV(raw string) ([]assistantRow, error) {
	if len(raw) > sheetLimit {
		return nil, errors.New("CSV exceeds 1 MiB.")
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\ufeff")))
	heading, err := r.Read()
	if err != nil {
		return nil, err
	}
	cols := map[string]int{}
	for i, h := range heading {
		k := strings.ToLower(strings.TrimSpace(h))
		switch k {
		case "email", "sender", "name", "subject", "body", "group", "cc", "bcc":
		default:
			return nil, fmt.Errorf("unsupported CSV column %q", k)
		}
		if _, ok := cols[k]; ok {
			return nil, fmt.Errorf("Duplicate column %q", k)
		}
		cols[k] = i
	}
	if _, ok := cols["email"]; !ok {
		return nil, errors.New("Include an email column in the CSV.")
	}
	var rows []assistantRow
	for {
		line, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		get := func(k string) string {
			if i, ok := cols[k]; ok {
				return strings.TrimSpace(line[i])
			}
			return ""
		}
		row := assistantRow{Email: get("email"), Sender: get("sender"), Name: get("name"), Subject: get("subject"), Body: get("body"), Group: get("group"), State: "ready"}
		for _, col := range []struct {
			name string
			out  *[]*mail.Address
		}{{"cc", &row.CC}, {"bcc", &row.BCC}} {
			if value := get(col.name); value != "" {
				list, e := mail.ParseAddressList(value)
				if e != nil {
					return nil, fmt.Errorf("invalid %s on row %d", col.name, len(rows)+2)
				}
				*col.out = list
			}
		}
		for _, addr := range []string{row.Email, row.Sender} {
			if addr == "" && row.Email != "" {
				continue
			}
			v, err := mail.ParseAddress(addr)
			if err != nil || v.Address != addr {
				return nil, fmt.Errorf("Invalid email address on row %d", len(rows)+2)
			}
		}
		if len(rows) >= 1000 {
			return nil, errors.New("Import up to 1,000 clients per sheet.")
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errors.New("The sheet has no clients.")
	}
	return rows, nil
}
func (h *Handler) assistantSheetPage(w http.ResponseWriter, r *http.Request, owner string, d views.ChatPageData) {
	ctx := r.Context()
	if r.Method == "POST" {
		var raw, filename string
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(sheetLimit); err != nil {
				http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			f, header, err := r.FormFile("sheet")
			if err != nil {
				http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
				return
			}
			defer f.Close()
			filename = header.Filename
			data, err := io.ReadAll(io.LimitReader(f, sheetLimit+1))
			if err != nil {
				http.Error(w, i18n.T(ctx, "server.error.invalid_form"), 400)
				return
			}
			raw = string(data)
		} else {
			raw = r.PostForm.Get("csv")
		}
		rows, err := parseAssistantCSV(raw)
		if err != nil {
			d.Sheet = true
			d.Notice = "assistant.csv_error"
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_ = views.ChatPage(d).Render(ctx, w)
			return
		}
		digest := sha256.Sum256([]byte(raw))
		id := hex.EncodeToString(digest[:])
		if !h.chatState.worker.TryLock() {
			http.Error(w, i18n.T(ctx, "assistant.busy"), 409)
			return
		}
		defer h.chatState.worker.Unlock()
		rec, err := h.readSheet(ctx, owner, id)
		if err == nil && rec.original == "" {
			rec.Rows = rows
			rec.Name = filename
			err = h.saveSheet(ctx, owner, &rec)
		}
		if err == nil {
			err = h.db.SetSetting(ctx, owner, activeSheetKey, id)
		}
		if err != nil {
			http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
			return
		}
		http.Redirect(w, r, "/assistant/sheet", 303)
		return
	}
	id, err := h.db.GetSetting(ctx, owner, activeSheetKey)
	if err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	rec, err := h.readSheet(ctx, owner, id)
	if err != nil {
		http.Error(w, i18n.T(ctx, "js.common.try_again"), 503)
		return
	}
	d.Sheet = true
	if rec.Job != nil {
		d.BatchProgress = fmt.Sprintf("%d / %d", rec.Job.Cursor, len(rec.Job.Indexes))
		d.BatchPause = rec.Job.Pause
	}
	for _, row := range rec.Rows {
		d.SheetRows = append(d.SheetRows, views.ChatSheetRow{Sender: row.Sender, Email: row.Email, Status: i18n.T(ctx, "assistant.state."+strings.ReplaceAll(row.State, " ", "_")), Detail: row.Detail})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.ChatPage(d).Render(ctx, w)
}
