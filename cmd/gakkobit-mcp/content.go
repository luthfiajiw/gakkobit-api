package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"nihon-no-hikari-api/internal/grammar"
	"nihon-no-hikari-api/internal/jlpt"
	"nihon-no-hikari-api/internal/kanji"
	"nihon-no-hikari-api/internal/kotoba"
	"nihon-no-hikari-api/internal/listening"
	"nihon-no-hikari-api/internal/question"
	"nihon-no-hikari-api/internal/reading"
	"nihon-no-hikari-api/pkg/ai"
)

func (a *contentServer) identity() (uuid.UUID, error) {
	a.client.mu.Lock()
	defer a.client.mu.Unlock()
	s, err := a.client.load()
	if err != nil {
		return uuid.Nil, err
	}
	return s.ID, nil
}
func (a *contentServer) admin(ctx context.Context, id uuid.UUID) error {
	status, _, b, err := a.client.request(ctx, "GET", "/admin/me", nil, nil, id)
	if err != nil {
		return err
	}
	var r struct {
		Success bool   `json:"success"`
		Role    string `json:"role"`
	}
	if status < 200 || status >= 300 {
		return apiError(status)
	}
	if json.Unmarshal(b, &r) != nil || !r.Success || r.Role != "Admin" {
		return errors.New("akses admin diperlukan")
	}
	return nil
}
func prepare(feature string, req, candidate, dest, current json.RawMessage) (any, error) {
	switch feature {
	case "question":
		var v *question.ContentDetailResponse
		if current != nil {
			v = new(question.ContentDetailResponse)
			if err := json.Unmarshal(current, v); err != nil {
				return nil, err
			}
		}
		return question.PrepareAgentDraft(req, candidate, dest, v)
	case "kotoba":
		var v *kotoba.Topic
		if current != nil {
			v = new(kotoba.Topic)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return kotoba.PrepareAgentDraft(req, candidate, dest, v)
	case "reading":
		var v *reading.AdminReadingDetail
		if current != nil {
			v = new(reading.AdminReadingDetail)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return reading.PrepareAgentDraft(req, candidate, dest, v)
	case "grammar":
		var v *grammar.AdminPointDetail
		if current != nil {
			v = new(grammar.AdminPointDetail)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return grammar.PrepareAgentDraft(req, candidate, dest, v)
	case "listening":
		var v *listening.AdminSetDetail
		if current != nil {
			v = new(listening.AdminSetDetail)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return listening.PrepareAgentDraft(req, candidate, dest, v)
	case "kanji":
		var v *kanji.AdminKanjiDetail
		if current != nil {
			v = new(kanji.AdminKanjiDetail)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return kanji.PrepareAgentDraft(req, candidate, dest, v)
	case "jlpt":
		var v *jlpt.AdminStimulusGroup
		if current != nil {
			v = new(jlpt.AdminStimulusGroup)
			if err := decodeData(current, v); err != nil {
				return nil, err
			}
		}
		return jlpt.PrepareAgentDraft(req, candidate, dest, v)
	}
	return nil, errors.New("fitur tidak dikenal")
}
func decodeData(raw []byte, out any) error {
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return err
	}
	if !e.Success || len(e.Data) == 0 || string(e.Data) == "null" {
		return errors.New("detail API tidak lengkap")
	}
	return json.Unmarshal(e.Data, out)
}
func (a *contentServer) previewRaw(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.preview = nil
	var in previewInput
	if err := ai.Decode(req.Params.Arguments, &in); err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "parameter pratinjau tidak valid"}}}, nil
	}
	_, out, err := a.makePreview(ctx, req, in)
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{StructuredContent: out, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil
}
func (a *contentServer) makePreview(ctx context.Context, _ *mcp.CallToolRequest, in previewInput) (*mcp.CallToolResult, any, error) {
	schema, ok := a.schemas[in.Feature]
	if !ok {
		return nil, nil, errors.New("fitur tidak dikenal")
	}
	if in.Action != "create" && in.Action != "append" {
		return nil, nil, errors.New("action harus create atau append")
	}
	if in.Action == "append" && !validID(in.TargetID) || in.Action == "create" && in.TargetID != "" {
		return nil, nil, errors.New("target_id wajib UUID untuk append saja")
	}
	if (in.Action == "append" || in.Feature == "jlpt") && len(in.Destination) != 0 {
		return nil, nil, errors.New("destination harus kosong")
	}
	if in.Feature == "kanji" && in.Action != "append" || in.Feature == "jlpt" && in.Action != "create" {
		return nil, nil, errors.New("action tidak didukung untuk fitur ini")
	}
	if in.Request == nil || in.Destination == nil || in.Candidate == nil {
		return nil, nil, errors.New("request, destination dan candidate harus objek")
	}
	if err := schema.Validate(in.Candidate); err != nil {
		return nil, nil, errors.New("bentuk candidate tidak sesuai schema panduan")
	}
	if in.TargetID != "" {
		target, _ := uuid.Parse(in.TargetID)
		in.TargetID = target.String()
	}
	id, err := a.identity()
	if err != nil {
		return nil, nil, err
	}
	if err = a.admin(ctx, id); err != nil {
		return nil, nil, err
	}
	p := &preview{id: uuid.New(), session: id, feature: in.Feature, action: in.Action, target: in.TargetID, path: "/admin/" + routes[in.Feature]}
	if in.Action == "append" {
		p.path += "/" + in.TargetID
		var h http.Header
		p.current, h, err = a.get(ctx, p.path, id)
		if err != nil {
			return nil, nil, err
		}
		p.targetState, err = snapshot(p.current, in.Feature, in.TargetID)
		if err != nil {
			return nil, nil, err
		}
		if in.Feature == "question" {
			p.revision = h.Get("X-Gakkobit-Draft-Revision")
			if p.revision == "" {
				return nil, nil, errors.New("backend perlu diperbarui untuk revisi draf question set")
			}
		}
	}
	if in.Feature == "kanji" {
		if _, exists := in.Request["id"]; exists {
			return nil, nil, errors.New("id Kanji ditentukan oleh target_id")
		}
		in.Request["id"] = in.TargetID
	}
	if in.Feature == "jlpt" {
		if v, ok := in.Request["stimulus_group_id"]; ok && v != nil && v != "" {
			s, ok := v.(string)
			if !ok || !validID(s) {
				return nil, nil, errors.New("stimulus_group_id tidak valid")
			}
			groupID, _ := uuid.Parse(s)
			s = groupID.String()
			in.Request["stimulus_group_id"] = s
			p.groupPath = "/admin/jlpt/stimulus-groups/" + s
			p.group, _, err = a.get(ctx, p.groupPath, id)
			if err != nil {
				return nil, nil, err
			}
			p.groupState, err = groupSnapshot(p.group, s)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if in.Action == "create" {
		var keys []struct{ field, route string }
		switch in.Feature {
		case "question":
			keys = []struct{ field, route string }{{"lesson_id", "lessons"}, {"module_id", "modules"}}
		case "grammar":
			keys = []struct{ field, route string }{{"topic_id", "grammar/topics"}}
		}
		for _, k := range keys {
			if val, ok := in.Destination[k.field]; ok && val != nil {
				s, ok := val.(string)
				if !ok || !validID(s) {
					return nil, nil, errors.New("ID tujuan tidak valid")
				}
				parent, _ := uuid.Parse(s)
				s = parent.String()
				in.Destination[k.field] = s
				if _, _, err = a.get(ctx, "/admin/"+k.route+"/"+s, id); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	req, _ := json.Marshal(in.Request)
	candidate, _ := json.Marshal(in.Candidate)
	dest, _ := json.Marshal(in.Destination)
	current := p.current
	if in.Feature == "jlpt" {
		current = p.group
	}
	result, err := prepare(in.Feature, req, candidate, dest, current)
	if err != nil {
		return nil, nil, err
	}
	if in.Feature == "jlpt" {
		items, ok := result.([]jlpt.QuestionInput)
		if !ok || len(items) == 0 {
			return nil, nil, errors.New("tidak ada soal valid")
		}
		for _, item := range items {
			b, e := json.Marshal(item)
			if e != nil {
				return nil, nil, e
			}
			p.bodies = append(p.bodies, b)
		}
	} else {
		b, e := json.Marshal(result)
		if e != nil {
			return nil, nil, e
		}
		p.bodies = [][]byte{b}
	}
	a.preview = p
	status := "draft"
	if in.Feature == "jlpt" || in.Feature == "kotoba" {
		status = "inactive"
	}
	return nil, map[string]any{"preview_id": p.id.String(), "feature": p.feature, "action": p.action, "target": p.target, "status": status, "changes": changesFor(in.Feature, in.Action, result, p.current), "review": reviewFields(in.Feature, in.Candidate)}, nil
}
func (a *contentServer) save(ctx context.Context, _ *mcp.CallToolRequest, in saveInput) (*mcp.CallToolResult, any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.preview
	if p == nil || in.PreviewID != p.id.String() {
		return nil, nil, errors.New("pratinjau tidak ditemukan atau sudah digunakan")
	}
	a.preview = nil
	if err := a.admin(ctx, p.session); err != nil {
		return nil, nil, err
	}
	if p.current != nil {
		raw, h, err := a.get(ctx, p.path, p.session)
		if err != nil {
			return nil, nil, err
		}
		state, err := snapshot(raw, p.feature, p.target)
		if err != nil || !bytes.Equal(state, p.targetState) || p.feature == "question" && h.Get("X-Gakkobit-Draft-Revision") != p.revision {
			return nil, nil, errors.New("target berubah; buat pratinjau baru")
		}
	}
	if p.group != nil {
		raw, _, err := a.get(ctx, p.groupPath, p.session)
		if err != nil {
			return nil, nil, err
		}
		state, err := groupSnapshot(raw, strings.TrimPrefix(p.groupPath, "/admin/jlpt/stimulus-groups/"))
		if err != nil || !bytes.Equal(state, p.groupState) {
			return nil, nil, errors.New("grup stimulus berubah; buat pratinjau baru")
		}
	}
	method := "POST"
	headers := http.Header{}
	if p.action == "append" {
		method = "PUT"
		if p.feature == "question" {
			method = "PATCH"
			headers.Set("X-Gakkobit-Draft-Revision", p.revision)
		}
	}
	saved := []string{}
	for i, body := range p.bodies {
		status, _, data, err := a.client.request(ctx, method, p.path, body, headers, p.session)
		var transport *transportError
		unknown := errors.As(err, &transport) || status >= 500
		var response struct {
			Success bool      `json:"success"`
			ID      uuid.UUID `json:"id"`
			Data    struct {
				ID uuid.UUID `json:"id"`
			} `json:"data"`
		}
		valid := err == nil && status >= 200 && status < 300 && json.Unmarshal(data, &response) == nil && response.Success
		var id uuid.UUID
		if p.action == "append" && p.feature == "question" {
			id, _ = uuid.Parse(p.target)
		} else {
			id = response.Data.ID
			if id == uuid.Nil {
				id = response.ID
			}
		}
		if !valid || id == uuid.Nil {
			if status >= 200 && status < 300 {
				unknown = true
			}
			notAttempted := []int{}
			for n := i + 2; n <= len(p.bodies); n++ {
				notAttempted = append(notAttempted, n)
			}
			message := "hasil penyimpanan tidak pasti; periksa lookup sebelum membuat pratinjau baru"
			if !unknown {
				if err != nil {
					message = err.Error()
				} else {
					message = rejectedMessage(status)
				}
			}
			fields := []string{}
			if status == 400 {
				fields = safeFieldNames(data)
			}
			return nil, map[string]any{"status": "failed", "saved_ids": saved, "saved_count": len(saved), "failed_index": i + 1, "not_attempted_indices": notAttempted, "outcome_unknown": unknown, "message": message, "field_errors": fields}, nil
		}
		saved = append(saved, id.String())
	}
	state := "draft"
	if p.feature == "jlpt" || p.feature == "kotoba" {
		state = "inactive"
	}
	return nil, map[string]any{"status": state, "saved_ids": saved, "saved_count": len(saved)}, nil
}
