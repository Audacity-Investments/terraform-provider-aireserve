package provider

import (
	"slices"
	"strings"
)

const fakeDefaultCredentialWorkspaceID = "abc12345-0000-4000-8000-000000000000"

type fakeCredentialWorkspace struct {
	Name             string
	UserIDs, TeamIDs []string
	HasKeyHistory    bool
}

func newFakeCredentialWorkspaces() map[string]*fakeCredentialWorkspace {
	return map[string]*fakeCredentialWorkspace{fakeDefaultCredentialWorkspaceID: {Name: "default"}}
}

func fakeCredentialWorkspaceOps() []map[string]any {
	op := func(id string, fields ...string) map[string]any {
		properties := make(map[string]any, len(fields))
		for _, field := range fields {
			properties[field] = struct{}{}
		}
		return map[string]any{"id": id, "inputSchema": map[string]any{"properties": properties}}
	}
	return []map[string]any{
		op("get_credential_workspace", "workspaceId"),
		op("list_credential_workspaces", "page"),
		op("create_credential_workspace", "name"),
		op("rename_credential_workspace", "workspaceId", "name"),
		op("delete_credential_workspace", "workspaceId"),
		op("set_credential_workspace_grant", "workspaceId", "subjectKind", "subjectId", "granted", "createOnly"),
	}
}

func (w *fakeCredentialWorkspace) summary(id string) map[string]any {
	return map[string]any{"id": id, "name": w.Name, "isDefault": id == fakeDefaultCredentialWorkspaceID}
}

func (f *fakeAdmin) dispatchCredentialWorkspaces(op string, in map[string]any) (reply, bool) {
	id := str(in, "workspaceId")
	w := f.workspaces[id]
	switch op {
	case "list_credential_workspaces":
		rows := make([]map[string]any, 0, len(f.workspaces))
		for id, w := range f.workspaces {
			rows = append(rows, w.summary(id))
		}
		return executed("Workspaces", inventoryPage(in, "workspaces", rows)), true
	case "create_credential_workspace":
		id = f.nextID("")
		w = &fakeCredentialWorkspace{}
	case "get_credential_workspace", "rename_credential_workspace", "delete_credential_workspace", "set_credential_workspace_grant":
		if w == nil {
			return notFound("No credential workspace with that ID"), true
		}
		if op == "get_credential_workspace" {
			row := w.summary(id)
			row["userIds"] = append([]string{}, w.UserIDs...)
			row["teamIds"] = append([]string{}, w.TeamIDs...)
			return executed("Workspace", row), true
		}
		if id == fakeDefaultCredentialWorkspaceID {
			return failed("Default workspace cannot be changed"), true
		}
	default:
		return reply{}, false
	}
	switch op {
	case "create_credential_workspace", "rename_credential_workspace":
		name := str(in, "name")
		for key, existing := range f.workspaces {
			if key != id && strings.EqualFold(name, existing.Name) {
				return failed("A workspace already has that name"), true
			}
		}
		w.Name = name
		f.workspaces[id] = w
	case "delete_credential_workspace":
		if w.HasKeyHistory {
			return failed("Workspace is not empty"), true
		}
		delete(f.workspaces, id)
	case "set_credential_workspace_grant":
		subject, kind := str(in, "subjectId"), str(in, "subjectKind")
		granted, ok := in["granted"].(bool)
		if !ok || subject == "" || (kind != "user" && kind != "team") {
			return refused(400, "invalid_input", "Invalid subject or grant status"), true
		}
		ids := &w.UserIDs
		if kind == "team" {
			ids = &w.TeamIDs
		}
		index := slices.Index(*ids, subject)
		if granted {
			if index >= 0 && in["createOnly"] == true {
				return failed("This access grant already exists. Import it first."), true
			}
			if index < 0 {
				*ids = append(*ids, subject)
			}
		} else {
			if _, present := in["createOnly"]; present {
				return refused(400, "invalid_input", "createOnly is only for grants"), true
			}
			if index >= 0 {
				*ids = slices.Delete(*ids, index, index+1)
			}
		}
		return executed("Grant updated", map[string]any{
			"workspaceId": id, "subjectKind": kind, "subjectId": subject, "granted": granted,
		}), true
	}
	return executed("Workspace updated", map[string]any{"id": id}), true
}
