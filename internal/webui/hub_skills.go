package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
)

const (
	skillsPath = "/hub/skills"
	// maxSkillRequest is a skill in base64, with its paths around it. A larger one
	// is sent ahead, as an archive.
	maxSkillRequest = skillconfig.InlineBytes * 2

	skillArchivesPath = "/hub/skill-archives"
	// maxArchiveRequest is an archive in base64. A larger one is sent ahead.
	maxArchiveRequest = skillconfig.MaxInline/3*4 + 64<<10
)

type skillView struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Digest      string    `json:"digest"`
	Enabled     bool      `json:"enabled"`
	Updated     time.Time `json:"date_updated"`
	// Erased is a skill that was removed here and is still at the nodes listed.
	Erased bool            `json:"erased,omitempty"`
	Nodes  []skillNodeView `json:"nodes"`
}

// skillNodeView is one skill at one node. Status is synced, pending, conflict,
// kept, failed, needs_update or detached; the last is one that is to be brought
// to the node once it attaches.
type skillNodeView struct {
	Node   uuid.UUID `json:"node"`
	Status string    `json:"status"`
	Error  string    `json:"error,omitempty"`
}

// skillHostView is a node as far as skills go. Local are the skills only it has,
// which are told of while it is attached.
type skillHostView struct {
	ID       uuid.UUID        `json:"id"`
	Name     string           `json:"name"`
	Attached bool             `json:"attached"`
	Outdated bool             `json:"needs_update,omitempty"`
	Error    string           `json:"error,omitempty"`
	Local    []localSkillView `json:"local"`
}

type localSkillView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

// serveSkills is how a signed-in user manages the skills this hub keeps for them
// and brings to their nodes. They are looked for among the user's own, so that
// those of anybody else do not exist here, for an administrator too.
func (a *browserAuth) serveSkills(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	if r.URL.Path == skillArchivesPath {
		a.inspectSkill(w, r, user)
		return
	}
	name, action, nested := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, skillsPath), "/"), "/")
	switch at := r.Method + " " + action; {
	case name == "" && !nested && r.Method == http.MethodGet:
		a.listSkills(w, r, user)
	case name == "" && !nested:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case skillconfig.ValidateName(name) != nil && at != "PUT ", nested && action != "resolve" && action != "adopt" && action != "archive":
		http.Error(w, "no such skill", http.StatusNotFound)
	case at == "PUT ":
		a.putSkill(w, r, user, name)
	case at == "GET archive":
		a.exportSkill(w, r, user, name)
	case at == "PATCH ":
		a.enableSkill(w, r, user, name)
	case at == "DELETE ":
		a.changedSkill(w, user, a.members.store.EraseSkill(r.Context(), user.ID, name))
	case at == "POST resolve":
		a.resolveSkill(w, r, user, name)
	case at == "POST adopt":
		a.adoptSkill(w, r, user, name)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// changedSkill answers a change to a user's skills, and has their nodes follow.
func (a *browserAuth) changedSkill(w http.ResponseWriter, user hubstore.User, err error) {
	switch {
	case err == nil:
		a.hub.mirror.changed(user.ID)
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, hubstore.ErrNoSkill):
		http.Error(w, "no such skill", http.StatusNotFound)
	case errors.Is(err, hubstore.ErrNoConflict):
		http.Error(w, "there is no conflict to resolve at that node", http.StatusConflict)
	case errors.Is(err, hubstore.ErrSkillLimit):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		unavailable(w, err)
	}
}

func decodeSkillRequest(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	return decodeRequest(w, r, limit, fmt.Sprintf("a skill within a request holds at most %d MiB; a larger one is sent ahead, to %s", skillconfig.InlineBytes>>20, skillArchivesPath), into)
}

// decodeRequest reads what somebody asks of the hub, and answers when that is not
// what it should be. large is what to say of a body over the limit.
func decodeRequest(w http.ResponseWriter, r *http.Request, limit int64, large string, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	err := d.Decode(into)
	var over *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case errors.As(err, &over):
		http.Error(w, large, http.StatusRequestEntityTooLarge)
	default:
		http.Error(w, "the request is not what was expected", http.StatusBadRequest)
	}
	return false
}

func (a *browserAuth) putSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string) {
	var req struct {
		Files []struct {
			Path       string `json:"path"`
			Data       []byte `json:"data"`
			Executable bool   `json:"executable"`
		} `json:"files"`
		// Archive is a zip or a gzipped tar, instead of files, and Path the
		// skill's directory in it.
		archiveRequest
		// Packed is an archive that is only how the files were sent.
		Packed  bool  `json:"packed"`
		Enabled *bool `json:"enabled"`
	}
	if !decodeSkillRequest(w, r, max(maxSkillRequest, maxArchiveRequest), &req) {
		return
	}
	if in := req.source(); in != nil {
		if len(req.Files) > 0 {
			http.Error(w, "a skill is stored from files or from an archive, not both", http.StatusBadRequest)
			return
		}
		_, files, _, err := a.skillSources(user).Contents(r.Context(), &api.SkillPutInput{Name: name, Archive: in, Packed: req.Packed})
		if err != nil {
			refuseArchive(w, err)
			return
		}
		a.keepSkill(w, r, user, name, files, req.Enabled)
		return
	}
	var files []skillconfig.File
	for _, f := range req.Files {
		files = append(files, skillconfig.File(f))
	}
	a.keepSkill(w, r, user, name, files, req.Enabled)
}

// archiveRequest is an archive in a request: itself, or the digest of one that
// was sent ahead. Path is the skill's directory in it.
type archiveRequest struct {
	Archive []byte `json:"archive"`
	Digest  string `json:"digest"`
	Path    string `json:"path"`
}

// source is what it names, nil for nothing. There is no URL among it: the hub
// fetches nothing.
func (r archiveRequest) source() *api.SkillArchive {
	if len(r.Archive) == 0 && r.Digest == "" {
		return nil
	}
	return &api.SkillArchive{Data: r.Archive, Digest: r.Digest, Path: r.Path}
}

func (a *browserAuth) skillSources(user hubstore.User) skillsource.Sources {
	return skillsource.Sources{Stage: a.members.archives, Owner: user.ID.String()}
}

func refuseArchive(w http.ResponseWriter, err error) {
	switch st := status.Convert(err); st.Code() {
	case codes.InvalidArgument:
		http.Error(w, st.Message(), http.StatusBadRequest)
	case codes.FailedPrecondition:
		http.Error(w, st.Message(), http.StatusConflict)
	default:
		unavailable(w, err)
	}
}

// uploadSkill takes an archive as it is, for the request that will name it by
// the digest that is answered. It goes to disk as it comes.
func (a *browserAuth) uploadSkill(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	if r.ContentLength < 0 {
		http.Error(w, "an archive is sent with its length", http.StatusLengthRequired)
		return
	}
	if r.ContentLength > skillconfig.MaxUpload {
		http.Error(w, skillconfig.TooLongToSend(r.ContentLength).Error(), http.StatusRequestEntityTooLarge)
		return
	}
	v, err := a.members.archives.Put(user.ID.String(), r.ContentLength, r.Body)
	if err != nil {
		refuseArchive(w, err)
		return
	}
	writeJSON(w, map[string]any{"digest": v.Digest, "size": v.Size})
}

// inspectSkill says what an archive has, before any of it is kept. The answer is
// the one a Manager gives to cxz.SkillService/Inspect. An archive by itself, which
// is not JSON, is only taken; see [browserAuth.uploadSkill].
func (a *browserAuth) inspectSkill(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Content-Type") == "application/octet-stream" {
		a.uploadSkill(w, r, user)
		return
	}
	var req archiveRequest
	if !decodeRequest(w, r, maxArchiveRequest, fmt.Sprintf("an archive within a request holds at most %d MiB; a larger one is sent ahead", skillconfig.MaxInline>>20), &req) {
		return
	}
	in := req.source()
	if in == nil {
		in = &api.SkillArchive{}
	}
	v, err := a.skillSources(user).Inspect(r.Context(), in)
	if err != nil {
		refuseArchive(w, err)
		return
	}
	b, err := protojson.Marshal(skillsource.Message(v))
	if err != nil {
		unavailable(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// exportSkill gives a skill the hub keeps, as the zip a Manager would.
func (a *browserAuth) exportSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string) {
	skills, err := a.members.store.Skills(r.Context(), user.ID)
	if err != nil {
		unavailable(w, err)
		return
	}
	i := slices.IndexFunc(skills, func(v hubstore.Skill) bool { return v.Name == name })
	if i < 0 {
		http.Error(w, "no such skill", http.StatusNotFound)
		return
	}
	_, files, err := a.members.store.SkillFiles(r.Context(), skills[i].ID)
	if errors.Is(err, hubstore.ErrNoSkill) {
		http.Error(w, "no such skill", http.StatusNotFound)
		return
	}
	var b []byte
	if err == nil {
		b, err = skillconfig.Pack(files)
	}
	if err != nil {
		unavailable(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
	_, _ = w.Write(b)
}

func (a *browserAuth) keepSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string, files []skillconfig.File, enabled *bool) {
	v, err := skillconfig.Check(name, files)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_, _, err = a.members.store.PutSkill(r.Context(), user.ID, name, v.Description, files, enabled)
	a.changedSkill(w, user, err)
}

func (a *browserAuth) enableSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeSkillRequest(w, r, 4096, &req) {
		return
	}
	if req.Enabled == nil {
		http.Error(w, "say whether it is enabled", http.StatusBadRequest)
		return
	}
	_, err := a.members.store.EnableSkill(r.Context(), user.ID, name, *req.Enabled)
	a.changedSkill(w, user, err)
}

// ownNode is a node of the user's own. Administering a hub is no way into what
// other people's nodes hold.
func (a *browserAuth) ownNode(w http.ResponseWriter, user hubstore.User, id uuid.UUID) *remote {
	node := a.hub.node(id)
	if node == nil || node.owner != user.ID {
		http.Error(w, "no such node", http.StatusNotFound)
		return nil
	}
	return node
}

func (a *browserAuth) resolveSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string) {
	var req struct {
		Node uuid.UUID `json:"node"`
		// Use is whose version stays at the node: "hub" or "node".
		Use string `json:"use"`
	}
	if !decodeSkillRequest(w, r, 4096, &req) {
		return
	}
	if req.Use != "hub" && req.Use != "node" {
		http.Error(w, `use the version of the "hub" or of the "node"`, http.StatusBadRequest)
		return
	}
	if node := a.ownNode(w, user, req.Node); node != nil {
		a.changedSkill(w, user, a.members.store.DecideNodeSkill(r.Context(), user.ID, node.ID, name, req.Use == "node"))
	}
}

// adoptSkill keeps at the hub what so far only one node has, as it is there and
// switched as it is there. From then on it is on every node.
func (a *browserAuth) adoptSkill(w http.ResponseWriter, r *http.Request, user hubstore.User, name string) {
	var req struct {
		Node uuid.UUID `json:"node"`
	}
	if !decodeSkillRequest(w, r, 4096, &req) {
		return
	}
	node := a.ownNode(w, user, req.Node)
	if node == nil {
		return
	}
	skills, err := a.members.store.Skills(r.Context(), user.ID)
	if err != nil {
		unavailable(w, err)
		return
	}
	for _, v := range skills {
		if v.Name == name && v.Erased.IsZero() {
			http.Error(w, "the hub already has a skill of that name", http.StatusConflict)
			return
		}
	}
	enabled, files, err := readNodeSkill(r.Context(), node, name)
	if err != nil {
		switch {
		case errors.Is(err, attach.ErrNotAttached):
			node.unreachable(w, attach.ErrNotAttached)
		case connect.CodeOf(err) == connect.CodeNotFound:
			http.Error(w, "the node has no such skill", http.StatusNotFound)
		case connect.CodeOf(err) == connect.CodeUnimplemented:
			http.Error(w, "the node needs an update of cxz before it can give its skills", http.StatusConflict)
		default:
			http.Error(w, "the node did not give the skill: "+brief(err), http.StatusBadGateway)
		}
		return
	}
	a.keepSkill(w, r, user, name, files, &enabled)
}

func readNodeSkill(ctx context.Context, node *remote, name string) (enabled bool, files []skillconfig.File, err error) {
	if node.detached() {
		return false, nil, attach.ErrNotAttached
	}
	api := newNodeSkillsClient(node)
	holds, err := api.list(ctx)
	if err != nil {
		return false, nil, err
	}
	for _, v := range holds {
		if v.GetName() == name {
			files, err = api.download(ctx, name)
			return v.GetEnabled(), files, err
		}
	}
	return false, nil, connect.NewError(connect.CodeNotFound, errors.New("no such skill"))
}

func (a *browserAuth) listSkills(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	// The store and the nodes' reports are not read at one moment, and a skill
	// passes between them: one just brought is in a report later than in the
	// store, and one just erased leaves the report before the store. So what is
	// only a node's is what it was reported to hold on both sides of reading the
	// store.
	nodes := a.hub.nodesOf(user.ID)
	held := map[uuid.UUID]map[string]bool{}
	for _, node := range nodes {
		report, _ := a.hub.mirror.skills(node.ID)
		held[node.ID] = map[string]bool{}
		for _, v := range report.holds {
			held[node.ID][v.GetName()] = true
		}
	}
	skills, err := a.members.store.Skills(r.Context(), user.ID)
	if err != nil {
		unavailable(w, err)
		return
	}
	records, err := a.members.store.NodeSkills(r.Context(), user.ID)
	if err != nil {
		unavailable(w, err)
		return
	}
	type at struct{ node, skill uuid.UUID }
	known := map[at]hubstore.NodeSkill{}
	for _, st := range records {
		known[at{st.Node, st.Skill}] = st
	}
	names := map[string]bool{}
	for _, v := range skills {
		names[v.Name] = true
	}

	hosts := []skillHostView{}
	reports := map[uuid.UUID]skillReport{}
	for _, node := range nodes {
		if !node.joined.Load() {
			continue
		}
		report, attached := a.hub.mirror.skills(node.ID)
		host := skillHostView{ID: node.ID, Name: node.Name(), Attached: attached, Outdated: report.outdated, Error: report.err, Local: []localSkillView{}}
		for _, v := range report.holds {
			if !names[v.GetName()] && held[node.ID][v.GetName()] {
				host.Local = append(host.Local, localSkillView{v.GetName(), v.GetDesc(), v.GetEnabled()})
			}
		}
		hosts, reports[node.ID] = append(hosts, host), report
	}

	out := []skillView{}
	for _, v := range skills {
		view := skillView{Name: v.Name, Description: v.Description, Digest: v.Digest, Enabled: v.Enabled, Updated: v.Updated, Erased: !v.Erased.IsZero(), Nodes: []skillNodeView{}}
		for _, host := range hosts {
			st, ok := known[at{host.ID, v.ID}]
			if view.Erased && !ok {
				continue
			}
			view.Nodes = append(view.Nodes, viewNodeSkill(v, st, host, reports[host.ID]))
		}
		out = append(out, view)
	}
	writeJSON(w, map[string]any{"skills": out, "nodes": hosts})
}

// viewNodeSkill says where a skill is at with a node. What was found or decided
// there stands whether or not the node is attached; what is left to do depends
// on the node.
func viewNodeSkill(v hubstore.Skill, st hubstore.NodeSkill, host skillHostView, report skillReport) skillNodeView {
	out := skillNodeView{Node: host.ID, Status: hubstore.SkillPending}
	current := st.Revision == v.Revision
	switch {
	case st.Status == hubstore.SkillConflict, st.Status == hubstore.SkillKept, st.Status == hubstore.SkillSynced && current:
		out.Status = st.Status
	case !host.Attached:
		out.Status = "detached"
	case report.outdated:
		out.Status = "needs_update"
	case st.Status == hubstore.SkillFailed && current:
		out.Status, out.Error = st.Status, st.Error
	case report.err != "":
		out.Status, out.Error = hubstore.SkillFailed, report.err
	}
	return out
}
