package provider

import (
	"fmt"
	"sort"
	"strings"
)

// fakeScim is the fake admin's SCIM state (AIR-1878): one directory, the
// groups the identity provider pushed (seeded by the tests, since no IdP
// pushes here), the mappings on top of them and the open sync issues. The
// replies mirror the `scim` op domain: set_* upserts and returns the row with
// a reconcile summary, get_scim_group_mapping answers not_found for an
// unknown id, remove_scim_group_mapping insists on keepMembers, and
// remove_scim_org_role_mapping refuses the last enterprise_admin mapping while
// role mapping is on.
type fakeScim struct {
	enabled            bool
	idpKind            string
	roleMappingEnabled bool
	tokenPrefix        string
	groups             map[string]*fakeScimGroup
	groupMappings      map[string]*fakeScimGroupMapping
	roleMappings       map[string]*fakeScimRoleMapping
	issues             []map[string]any
}

type fakeScimGroup struct {
	ID, DisplayName string
	ExternalID      *string
	Active          bool
	MemberCount     int64
}

type fakeScimGroupMapping struct {
	ID, GroupID, TeamID string
	Precedence          int64
	Placed              int64
}

type fakeScimRoleMapping struct {
	ID, GroupID, Role string
	Precedence        int64
}

func newFakeScim() *fakeScim {
	return &fakeScim{
		groups:        map[string]*fakeScimGroup{},
		groupMappings: map[string]*fakeScimGroupMapping{},
		roleMappings:  map[string]*fakeScimRoleMapping{},
		issues:        []map[string]any{},
	}
}

// enableScim seeds a connected Okta directory with roles following groups.
func (f *fakeAdmin) enableScim(roleMapping bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scim.enabled, f.scim.idpKind, f.scim.roleMappingEnabled, f.scim.tokenPrefix = true, "okta", roleMapping, "aireserve_scim_k3"
}

// pushScimGroup seeds a group as the identity provider's push would.
func (f *fakeAdmin) pushScimGroup(displayName string, externalID *string, members int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := &fakeScimGroup{ID: f.nextID("9c1a"), DisplayName: displayName, ExternalID: externalID, Active: true, MemberCount: members}
	f.scim.groups[g.ID] = g
	return g.ID
}

// addScimIssue seeds an open sync issue.
func (f *fakeAdmin) addScimIssue(userEmail, kind, detail string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scim.issues = append(f.scim.issues, map[string]any{
		"id": f.nextID("15e5"), "userId": f.nextID("5e11"), "userEmail": userEmail, "kind": kind, "detail": detail, "updatedAt": fakeNow,
	})
}

func (f *fakeAdmin) scimGroupMappingView(m *fakeScimGroupMapping) map[string]any {
	g := f.scim.groups[m.GroupID]
	teamName := ""
	if t, ok := f.teams[m.TeamID]; ok {
		teamName = t.Name
	}
	return map[string]any{
		"id": m.ID, "groupId": m.GroupID, "groupDisplayName": g.DisplayName, "groupActive": g.Active,
		"teamId": m.TeamID, "teamName": teamName, "precedence": m.Precedence, "placedCount": m.Placed,
		"createdAt": fakeNow, "updatedAt": fakeNow,
	}
}

func (f *fakeAdmin) scimRoleMappingView(m *fakeScimRoleMapping) map[string]any {
	g := f.scim.groups[m.GroupID]
	return map[string]any{
		"id": m.ID, "groupId": m.GroupID, "groupDisplayName": g.DisplayName, "groupActive": g.Active,
		"role": m.Role, "precedence": m.Precedence, "createdAt": fakeNow, "updatedAt": fakeNow,
	}
}

func scimReconcile(teamMoves, roleChanges int64) map[string]any {
	return map[string]any{"usersConsidered": teamMoves + roleChanges, "teamMoves": teamMoves, "roleChanges": roleChanges, "issues": []any{}}
}

func precedenceIn(in map[string]any) (int64, reply, bool) {
	raw, has := in["precedence"]
	if !has || raw == nil {
		return 100, reply{}, true
	}
	n, ok := raw.(float64)
	if !ok || n != float64(int64(n)) || n < 1 || n > 10_000 {
		return 0, refused(400, "invalid_input", "precedence: Number must be greater than or equal to 1"), false
	}
	return int64(n), reply{}, true
}

// dispatchScim answers the scim ops; false for one it does not know.
func (f *fakeAdmin) dispatchScim(op string, in map[string]any) (reply, bool) {
	s := f.scim
	requireEnabled := func() (reply, bool) {
		if !s.enabled {
			return refused(400, "invalid_input", "SCIM provisioning is not enabled for this organization."), false
		}
		return reply{}, true
	}
	switch op {
	case "get_scim_directory":
		if !s.enabled {
			return executed("SCIM provisioning is not enabled; enable_scim turns it on", map[string]any{
				"_note": "n", "enabled": false, "id": nil, "idpKind": nil, "roleMappingEnabled": false, "baseUrl": nil,
				"tokenPrefix": nil, "tokenSuffix": nil, "tokenCreatedAt": nil, "previousTokenGraceUntil": nil, "lastRequestAt": nil,
				"managedUsers": 0, "groups": 0, "openIssues": 0, "prerequisiteProblem": nil, "createdAt": nil, "disabledAt": nil,
			}), true
		}
		managed := int64(0)
		for _, u := range f.org.users {
			if u.ManagedBy != nil {
				managed++
			}
		}
		return executed("SCIM provisioning is on", map[string]any{
			"_note": "n", "enabled": true, "id": "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "idpKind": s.idpKind,
			"roleMappingEnabled": s.roleMappingEnabled, "baseUrl": "https://api.aireserve.com/scim/v2",
			"tokenPrefix": s.tokenPrefix, "tokenSuffix": "9q2m", "tokenCreatedAt": fakeNow, "previousTokenGraceUntil": nil,
			"lastRequestAt": fakeNow, "managedUsers": managed, "groups": int64(len(s.groups)), "openIssues": int64(len(s.issues)),
			"prerequisiteProblem": nil, "createdAt": fakeNow, "disabledAt": nil,
		}), true
	case "set_scim_role_mapping_enabled":
		if rep, ok := requireEnabled(); !ok {
			return rep, true
		}
		want, ok := in["enabled"].(bool)
		if !ok {
			return refused(400, "invalid_input", "Specify enabled"), true
		}
		changed := want != s.roleMappingEnabled
		if changed && want {
			hasAdmin := false
			for _, m := range s.roleMappings {
				hasAdmin = hasAdmin || m.Role == "enterprise_admin"
			}
			if !hasAdmin {
				return failed("Map at least one group to the enterprise admin role"), true
			}
		}
		s.roleMappingEnabled = want
		return executed("Role mapping configured", map[string]any{"enabled": want, "changed": changed, "reconcile": scimReconcile(0, 0)}), true
	case "list_scim_groups":
		groups := []map[string]any{}
		for _, g := range sortedScimGroups(s.groups) {
			if want := str(in, "displayName"); want != "" && !strings.EqualFold(want, g.DisplayName) {
				continue
			}
			if want := str(in, "externalId"); want != "" && (g.ExternalID == nil || *g.ExternalID != want) {
				continue
			}
			groups = append(groups, map[string]any{
				"id": g.ID, "externalId": g.ExternalID, "displayName": g.DisplayName, "active": g.Active,
				"memberCount": g.MemberCount, "createdAt": fakeNow, "updatedAt": fakeNow,
			})
		}
		return executed("groups", map[string]any{"_note": "n", "groups": groups, "totalCount": len(groups)}), true
	case "list_scim_group_mappings":
		mappings := []map[string]any{}
		for _, m := range sortedGroupMappings(s.groupMappings) {
			mappings = append(mappings, f.scimGroupMappingView(m))
		}
		return executed("mappings", map[string]any{"_note": "n", "mappings": mappings, "totalCount": len(mappings)}), true
	case "get_scim_group_mapping":
		m, ok := s.groupMappings[str(in, "mappingId")]
		if !ok {
			return notFound("No group mapping with that id exists in this organization."), true
		}
		return executed("mapping", f.scimGroupMappingView(m)), true
	case "set_scim_group_mapping":
		if rep, ok := requireEnabled(); !ok {
			return rep, true
		}
		g, ok := s.groups[str(in, "groupId")]
		if !ok {
			return failed("No group with that id was pushed to this organization."), true
		}
		if _, ok := f.teams[str(in, "teamId")]; !ok {
			return refused(400, "invalid_input", "No team with that id is visible to you"), true
		}
		precedence, rep, ok := precedenceIn(in)
		if !ok {
			return rep, true
		}
		var mapping *fakeScimGroupMapping
		for _, m := range s.groupMappings {
			if m.GroupID == g.ID && m.TeamID == str(in, "teamId") {
				mapping = m
			}
		}
		created := mapping == nil
		if created {
			mapping = &fakeScimGroupMapping{ID: f.nextID("3f7c"), GroupID: g.ID, TeamID: str(in, "teamId"), Placed: g.MemberCount}
			s.groupMappings[mapping.ID] = mapping
		}
		mapping.Precedence = precedence
		moves := int64(0)
		if created {
			moves = g.MemberCount
		}
		return executed("mapping set", map[string]any{"mapping": f.scimGroupMappingView(mapping), "created": created, "reconcile": scimReconcile(moves, 0)}), true
	case "remove_scim_group_mapping":
		if rep, ok := requireEnabled(); !ok {
			return rep, true
		}
		keep, has := in["keepMembers"].(bool)
		if !has {
			return failed("Say whether the people this mapping placed keep their team (keepMembers true) or move to Unassigned (false)."), true
		}
		m, ok := s.groupMappings[str(in, "mappingId")]
		if !ok {
			return notFound("No group mapping with that id exists in this organization."), true
		}
		delete(s.groupMappings, m.ID)
		moves := int64(0)
		if !keep {
			moves = m.Placed
		}
		return executed("mapping removed", map[string]any{"reconcile": scimReconcile(moves, 0)}), true
	case "list_scim_org_role_mappings":
		mappings := []map[string]any{}
		for _, m := range sortedRoleMappings(s.roleMappings) {
			mappings = append(mappings, f.scimRoleMappingView(m))
		}
		return executed("mappings", map[string]any{"_note": "n", "mappings": mappings, "roleMappingEnabled": s.roleMappingEnabled, "totalCount": len(mappings)}), true
	case "set_scim_org_role_mapping":
		if rep, ok := requireEnabled(); !ok {
			return rep, true
		}
		g, ok := s.groups[str(in, "groupId")]
		if !ok {
			return failed("No group with that id was pushed to this organization."), true
		}
		role := str(in, "role")
		if role != "enterprise_admin" && role != "viewer" && role != "user" {
			return refused(400, "invalid_input", "role: Invalid enum value"), true
		}
		precedence, rep, ok := precedenceIn(in)
		if !ok {
			return rep, true
		}
		var mapping *fakeScimRoleMapping
		for _, m := range s.roleMappings {
			if m.GroupID == g.ID {
				mapping = m
			}
		}
		created := mapping == nil
		if created {
			mapping = &fakeScimRoleMapping{ID: f.nextID("5d0e"), GroupID: g.ID}
			s.roleMappings[mapping.ID] = mapping
		}
		mapping.Role, mapping.Precedence = role, precedence
		changes := int64(0)
		if s.roleMappingEnabled {
			changes = g.MemberCount
		}
		return executed("role mapping set", map[string]any{"mapping": f.scimRoleMappingView(mapping), "created": created, "reconcile": scimReconcile(0, changes)}), true
	case "remove_scim_org_role_mapping":
		if rep, ok := requireEnabled(); !ok {
			return rep, true
		}
		m, ok := s.roleMappings[str(in, "mappingId")]
		if !ok {
			return notFound("No organization role mapping with that id exists in this organization."), true
		}
		if s.roleMappingEnabled && m.Role == "enterprise_admin" {
			admins := 0
			for _, other := range s.roleMappings {
				if other.Role == "enterprise_admin" && s.groups[other.GroupID].Active {
					admins++
				}
			}
			if admins <= 1 {
				return failed("This is the only group that grants the enterprise admin role while role mapping is on. Map another group to it first, or turn role mapping off."), true
			}
		}
		delete(s.roleMappings, m.ID)
		return executed("role mapping removed", map[string]any{"reconcile": scimReconcile(0, 0)}), true
	case "list_scim_sync_issues":
		return executed("issues", map[string]any{"_note": "n", "issues": s.issues, "totalCount": len(s.issues)}), true
	}
	return reply{}, false
}

func sortedScimGroups(groups map[string]*fakeScimGroup) []*fakeScimGroup {
	out := make([]*fakeScimGroup, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedGroupMappings(mappings map[string]*fakeScimGroupMapping) []*fakeScimGroupMapping {
	out := make([]*fakeScimGroupMapping, 0, len(mappings))
	for _, m := range mappings {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedRoleMappings(mappings map[string]*fakeScimRoleMapping) []*fakeScimRoleMapping {
	out := make([]*fakeScimRoleMapping, 0, len(mappings))
	for _, m := range mappings {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// scimManagedRefusal mirrors the server's rail on a member the identity
// provider writes (AIR-1878): their name, their active state and, while a
// mapping placed them, their team are the provider's; their role too while
// roles follow groups.
func (f *fakeAdmin) scimManagedRefusal(u *fakeUser, field string) (reply, bool) {
	if u.ManagedBy == nil {
		return reply{}, false
	}
	idp := map[string]string{"okta": "Okta", "entra": "Microsoft Entra ID"}[*u.ManagedBy]
	if idp == "" {
		idp = "the identity provider"
	}
	switch field {
	case "name":
		return failed(fmt.Sprintf("This person's name comes from %s. Change it there; it updates here on the next sync.", idp)), true
	case "status":
		return failed(fmt.Sprintf("This person's access is managed by %s. Deactivate or reactivate them there; the change lands here within a minute.", idp)), true
	case "team":
		if !u.MappedTeam {
			return reply{}, false
		}
		return failed(fmt.Sprintf("This person's team follows the groups %s sends. Change the group mapping on the provisioning card, or their groups in %s.", idp, idp)), true
	case "role":
		if !f.scim.roleMappingEnabled {
			return reply{}, false
		}
		return failed(fmt.Sprintf("This person's role follows the groups %s sends. Change the role mapping on the provisioning card, or their groups in %s.", idp, idp)), true
	}
	return reply{}, false
}
