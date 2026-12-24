package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// snapshot only compares stable optimistic-lock and placement fields, never signed URLs.
func snapshot(raw json.RawMessage, feature, target string) ([]byte, error) {
	var env struct {
		Success bool                       `json:"success"`
		Data    map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || !env.Success || env.Data == nil {
		return nil, errors.New("detail target tidak lengkap")
	}
	d := env.Data
	var id uuid.UUID
	if json.Unmarshal(d["id"], &id) != nil || id == uuid.Nil || id.String() != target {
		return nil, errors.New("identitas target tidak cocok")
	}
	var version json.Number
	decoder := json.NewDecoder(bytes.NewReader(d["version"]))
	decoder.UseNumber()
	if decoder.Decode(&version) != nil {
		return nil, errors.New("versi target tidak tersedia")
	}
	v, err := strconv.ParseInt(string(version), 10, 64)
	if err != nil || v < 1 {
		return nil, errors.New("versi target tidak valid")
	}
	flag := "is_published"
	if feature == "kotoba" {
		flag = "is_active"
	}
	var status bool
	if len(d[flag]) == 0 || string(d[flag]) == "null" || json.Unmarshal(d[flag], &status) != nil || status {
		return nil, errors.New("target aktif atau status tidak tersedia")
	}
	fields := map[string]any{"id": id.String(), "version": v, flag: status}
	if feature == "question" {
		for _, k := range []string{"archived_at", "kind", "skill", "lesson_id", "module_id"} {
			rawValue, ok := d[k]
			if !ok {
				return nil, errors.New("status atau penempatan question set tidak lengkap")
			}
			var value any
			if json.Unmarshal(rawValue, &value) != nil {
				return nil, errors.New("status question set tidak valid")
			}
			fields[k] = value
		}
		if fields["archived_at"] != nil || fields["skill"] != "reading" {
			return nil, errors.New("question set tidak lagi dapat diedit")
		}
		kind, ok := fields["kind"].(string)
		if !ok || (kind != "practice" && kind != "final_exam") {
			return nil, errors.New("penempatan question set tidak valid")
		}
		var lesson, module *uuid.UUID
		if json.Unmarshal(d["lesson_id"], &lesson) != nil || json.Unmarshal(d["module_id"], &module) != nil || (lesson != nil && *lesson == uuid.Nil) || (module != nil && *module == uuid.Nil) || (kind == "practice" && (lesson == nil || module != nil)) || (kind == "final_exam" && (module == nil || lesson != nil)) {
			return nil, errors.New("penempatan question set tidak valid")
		}
		if lesson != nil {
			fields["lesson_id"] = lesson.String()
		}
		if module != nil {
			fields["module_id"] = module.String()
		}
	}
	return json.Marshal(fields)
}
func groupSnapshot(raw json.RawMessage, target string) ([]byte, error) {
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			ID        uuid.UUID `json:"id"`
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || !env.Success || env.Data.ID == uuid.Nil || env.Data.ID.String() != target || env.Data.UpdatedAt.IsZero() {
		return nil, errors.New("identitas atau versi grup stimulus tidak lengkap")
	}
	return json.Marshal(env.Data)
}
func reviewFields(feature string, candidate map[string]any) any {
	if feature != "reading" && feature != "jlpt" {
		return nil
	}
	items, ok := candidate["questions"].([]any)
	if !ok {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, entry := range items {
		obj, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if feature == "reading" {
			evidence, _ := obj["evidence"].(string)
			out = append(out, map[string]any{"evidence": strings.TrimSpace(evidence)})
		} else {
			rationale, _ := obj["difficulty_rationale"].(string)
			out = append(out, map[string]any{"difficulty": obj["difficulty"], "difficulty_rationale": strings.TrimSpace(rationale)})
		}
	}
	return out
}
func changesFor(feature, action string, result any, current json.RawMessage) any {
	if action != "append" {
		return result
	}
	b, err := json.Marshal(result)
	if err != nil {
		return result
	}
	var changes map[string]any
	if json.Unmarshal(b, &changes) != nil {
		return result
	}
	var env struct {
		Data  map[string]any `json:"data"`
		Draft map[string]any `json:"draft"`
	}
	if json.Unmarshal(current, &env) != nil {
		return result
	}
	old := env.Data
	if feature == "question" && env.Draft != nil {
		old = env.Draft
	}
	field := map[string]string{"question": "questions", "kotoba": "vocabulary", "reading": "questions", "grammar": "examples", "listening": "items", "kanji": "manual_examples"}[feature]
	if field != "" {
		if list, ok := changes[field].([]any); ok {
			prior, _ := old[field].([]any)
			if len(prior) <= len(list) {
				changes[field] = list[len(prior):]
			}
		}
	}
	return changes
}
func safeFieldNames(raw []byte) []string {
	var e struct {
		FieldErrors map[string]any `json:"field_errors"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	out := make([]string, 0, len(e.FieldErrors))
	for field := range e.FieldErrors {
		if len(field) == 0 || len(field) > 100 {
			continue
		}
		safe := true
		for _, r := range field {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_-.[]", r)) {
				safe = false
				break
			}
		}
		if safe {
			out = append(out, field)
		}
	}
	return out
}
func rejectedMessage(status int) string {
	switch status {
	case 400:
		return "parameter atau kolom tidak valid"
	case 401:
		return errLogin.Error()
	case 403:
		return "akses ditolak"
	case 404:
		return "target tidak ditemukan"
	case 409:
		return "target berubah; buat pratinjau baru"
	case 503:
		return "ketergantungan API tidak tersedia"
	}
	return fmt.Sprintf("penyimpanan ditolak (HTTP %d)", status)
}
