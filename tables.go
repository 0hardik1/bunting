package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// The server prints the table: the same columns that kubectl get shows,
// for built-in kinds and for custom resources with printer columns.
const tableAccept = "application/json;as=Table;v=v1;g=meta.k8s.io,application/json;as=Table;v=v1beta1;g=meta.k8s.io,application/json"

// TableRequest selects the objects of one kind.
type TableRequest struct {
	Context       string `json:"context"`
	Key           string `json:"key"`
	Namespace     string `json:"namespace"`
	LabelSelector string `json:"labelSelector"`
	FieldSelector string `json:"fieldSelector"`
	// IncludeObject puts the full object in each row. Without it, rows
	// contain only the metadata.
	IncludeObject bool `json:"includeObject"`
	// YAML adds the YAML text of each object. It needs IncludeObject.
	YAML bool `json:"yaml"`
	// Reveal shows the values of Secrets. Without it they are masked.
	Reveal bool `json:"reveal"`
}

type Column struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Format      string `json:"format"`
	Description string `json:"description"`
	Priority    int32  `json:"priority"`
}

type OwnerRef struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller bool   `json:"controller"`
}

type Row struct {
	UID       string            `json:"uid"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Created   string            `json:"created"`
	Deleting  bool              `json:"deleting"`
	Cells     []any             `json:"cells"`
	Labels    map[string]string `json:"labels"`
	Owners    []OwnerRef        `json:"owners"`
	// Object is the full object. For a list of events it is an eventView:
	// only the fields that the UI shows.
	Object any    `json:"object,omitempty"`
	YAML   string `json:"yaml,omitempty"`
	// Managed comes with YAML: the managers of the labels and annotations.
	Managed *Managed `json:"managed,omitempty"`
	rv      string
}

// FieldManager is one entry of metadata.managedFields: a client that set
// fields of the object. Operation is "Apply" (server-side apply) or
// "Update" (all other writes). Time is the last write of this manager to
// the object, not the time of each field.
type FieldManager struct {
	Manager     string `json:"manager"`
	Operation   string `json:"operation"`
	Subresource string `json:"subresource,omitempty"`
	Time        string `json:"time,omitempty"`
}

// Managed tells which managers own the labels and the annotations of an
// object. The numbers are indexes of Managers. Two managers can own the
// same key, and a key can have no manager.
type Managed struct {
	Managers    []FieldManager   `json:"managers"`
	Labels      map[string][]int `json:"labels,omitempty"`
	Annotations map[string][]int `json:"annotations,omitempty"`
}

type TableResult struct {
	Context   string   `json:"context"`
	Key       string   `json:"key"`
	Namespace string   `json:"namespace"`
	Columns   []Column `json:"columns"`
	Rows      []Row    `json:"rows"`
	// Truncated tells that the cluster has more objects than maxRows, and
	// that Rows has only the first ones.
	Truncated bool `json:"truncated,omitempty"`
	rv        string
	// remaining is the number of objects on the pages after this one, if
	// the server told it. Zero: there are none, or the number is not known.
	remaining int64
}

// SubEvent is sent with the "sub" event name. Reset replaces all rows.
// Complete tells that all pages of the list have arrived. Truncated comes
// with Complete: the list stopped at maxRows and the cluster has more.
// Status is "reconnecting" when the watch fails, and "live" when it is
// connected again.
type SubEvent struct {
	ID        string       `json:"id"`
	Reset     *TableResult `json:"reset,omitempty"`
	Upserts   []Row        `json:"upserts,omitempty"`
	Deletes   []string     `json:"deletes,omitempty"`
	Status    string       `json:"status,omitempty"`
	Error     string       `json:"error,omitempty"`
	Complete  bool         `json:"complete,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

// SubResult is returned by Subscribe. When Partial is true, Table has only
// the first page of a long list. The other pages arrive as "sub" events,
// and the last one has Complete set.
type SubResult struct {
	ID      string       `json:"id"`
	Table   *TableResult `json:"table"`
	Partial bool         `json:"partial"`
}

type subscription struct {
	context string
	cancel  context.CancelFunc
	// Set for a log stream.
	logs *logStream
}

func (cl *Cluster) tableRequest(ctx context.Context, k Kind, req TableRequest, watch bool, rv, cont string) ([]byte, io.ReadCloser, error) {
	r := cl.raw.Get().AbsPath(k.basePath(req.Namespace)).SetHeader("Accept", tableAccept)
	if req.IncludeObject {
		r = r.Param("includeObject", "Object")
	} else {
		r = r.Param("includeObject", "Metadata")
	}
	if req.LabelSelector != "" {
		r = r.Param("labelSelector", req.LabelSelector)
	}
	if req.FieldSelector != "" {
		r = r.Param("fieldSelector", req.FieldSelector)
	}
	if watch {
		// With bookmarks, the server tells the watch its current version
		// about one time each minute. See watchOnce.
		r = r.Param("watch", "true").Param("allowWatchBookmarks", "true")
		if rv != "" {
			r = r.Param("resourceVersion", rv)
		}
		s, err := r.Stream(ctx)
		return nil, s, err
	}
	r = r.Param("limit", pageSize)
	if cont != "" {
		r = r.Param("continue", cont)
	}
	b, err := r.Do(ctx).Raw()
	return b, nil, err
}

// ListTable returns the objects of one kind once.
func (a *App) ListTable(req TableRequest) (*TableResult, error) {
	cl, err := a.cluster(req.Context)
	if err != nil {
		return nil, err
	}
	ctx, cancel := withTimeout(45 * time.Second)
	defer cancel()
	return cl.listTable(ctx, req)
}

const (
	maxRows  = 20000
	pageSize = "500"
)

// listPage reads one page of a list. It returns the token for the next
// page, which is empty on the last page.
func (cl *Cluster) listPage(ctx context.Context, k Kind, req TableRequest, cont string) (*TableResult, string, error) {
	b, _, err := cl.tableRequest(ctx, k, req, false, "", cont)
	if err != nil {
		return nil, "", err
	}
	var t metav1.Table
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, "", fmt.Errorf("the server did not return a table: %v", err)
	}
	res := &TableResult{Context: req.Context, Key: req.Key, Namespace: req.Namespace, rv: t.ResourceVersion}
	if t.RemainingItemCount != nil {
		res.remaining = *t.RemainingItemCount
	}
	res.Columns = convertColumns(t.ColumnDefinitions)
	res.Rows = make([]Row, 0, len(t.Rows))
	for _, r := range t.Rows {
		res.Rows = append(res.Rows, convertRow(r, req))
	}
	return res, t.Continue, nil
}

// listTable reads all pages of a list, up to maxRows rows.
func (cl *Cluster) listTable(ctx context.Context, req TableRequest) (*TableResult, error) {
	k, err := cl.kind(req.Key)
	if err != nil {
		return nil, err
	}
	var res *TableResult
	cont := ""
	for {
		page, next, err := cl.listPage(ctx, k, req, cont)
		if err != nil {
			return nil, errors.New(apiErrorText(err))
		}
		if res == nil {
			res = page
		} else {
			res.Rows = append(res.Rows, page.Rows...)
			res.rv = page.rv
		}
		cont = next
		if cont == "" || len(res.Rows) >= maxRows {
			break
		}
	}
	res.Truncated = cont != ""
	return res, nil
}

func apiErrorText(err error) string {
	if s, ok := err.(apierrors.APIStatus); ok {
		st := s.Status()
		switch st.Code {
		case http.StatusForbidden:
			return "Access denied. Your user cannot list this resource here. " + st.Message
		case http.StatusNotFound:
			return "Not found: " + st.Message
		}
		if st.Message != "" {
			return st.Message
		}
	}
	return friendlyError(err)
}

func convertColumns(defs []metav1.TableColumnDefinition) []Column {
	cols := make([]Column, 0, len(defs))
	for _, d := range defs {
		cols = append(cols, Column{Name: d.Name, Type: d.Type, Format: d.Format, Description: d.Description, Priority: d.Priority})
	}
	return cols
}

type rowObject struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Metadata   struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		UID               string            `json:"uid"`
		ResourceVersion   string            `json:"resourceVersion"`
		CreationTimestamp string            `json:"creationTimestamp"`
		DeletionTimestamp *string           `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
		OwnerReferences   []OwnerRef        `json:"ownerReferences"`
	} `json:"metadata"`
}

// eventView is the part of an Event that the UI shows. A list of events can
// have tens of thousands of rows that change all the time, so the rows
// carry these fields only, not the full objects.
type eventView struct {
	Type           string       `json:"type,omitempty"`
	Reason         string       `json:"reason,omitempty"`
	Message        string       `json:"message,omitempty"`
	Count          int32        `json:"count,omitempty"`
	FirstTimestamp string       `json:"firstTimestamp,omitempty"`
	LastTimestamp  string       `json:"lastTimestamp,omitempty"`
	EventTime      string       `json:"eventTime,omitempty"`
	Series         *eventSeries `json:"series,omitempty"`
	InvolvedObject *eventRef    `json:"involvedObject,omitempty"`
	Source         *eventSource `json:"source,omitempty"`
	Reporting      string       `json:"reportingComponent,omitempty"`
}

type eventSeries struct {
	Count            int32  `json:"count,omitempty"`
	LastObservedTime string `json:"lastObservedTime,omitempty"`
}

type eventRef struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name,omitempty"`
	FieldPath  string `json:"fieldPath,omitempty"`
}

type eventSource struct {
	Component string `json:"component,omitempty"`
}

// eventRow reads the metadata and the view of an event in one pass.
type eventRow struct {
	rowObject
	eventView
}

// eventsKey is the key of the core events. The other events API
// (events.k8s.io) is hidden, see hiddenKinds.
const eventsKey = "events"

func (row *Row) setMeta(ro *rowObject) {
	m := ro.Metadata
	row.UID = m.UID
	row.Name = m.Name
	row.Namespace = m.Namespace
	row.Created = m.CreationTimestamp
	row.Deleting = m.DeletionTimestamp != nil
	row.Labels = m.Labels
	row.Owners = m.OwnerReferences
	row.rv = m.ResourceVersion
}

func convertRow(r metav1.TableRow, req TableRequest) Row {
	cells := make([]any, len(r.Cells))
	copy(cells, r.Cells)
	row := Row{Cells: cells}
	raw := r.Object.Raw
	if len(raw) == 0 {
		return row
	}
	switch {
	case req.IncludeObject && req.Key == eventsKey && !req.YAML:
		var ev eventRow
		if err := json.Unmarshal(raw, &ev); err == nil {
			row.setMeta(&ev.rowObject)
			row.Object = &ev.eventView
		}
	case req.IncludeObject:
		// One pass: the metadata comes from the same map as the object.
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err == nil {
			row.setMetaFromMap(obj)
			if req.YAML {
				// The page of one object. cleanObject removes managedFields,
				// so read them first.
				row.Managed = fieldManagers(obj)
			}
			cleanObject(obj, req.Reveal)
			row.Object = obj
			if req.YAML {
				if y, err := yaml.Marshal(obj); err == nil {
					row.YAML = string(y)
				}
			}
		}
	default:
		var ro rowObject
		if err := json.Unmarshal(raw, &ro); err == nil {
			row.setMeta(&ro)
		}
	}
	if row.UID == "" {
		row.UID = row.Namespace + "/" + row.Name
	}
	return row
}

// setMetaFromMap reads the same fields as setMeta from a decoded object.
func (row *Row) setMetaFromMap(obj map[string]any) {
	md, _ := obj["metadata"].(map[string]any)
	if md == nil {
		return
	}
	str := func(k string) string {
		s, _ := md[k].(string)
		return s
	}
	row.UID = str("uid")
	row.Name = str("name")
	row.Namespace = str("namespace")
	row.Created = str("creationTimestamp")
	row.Deleting = md["deletionTimestamp"] != nil
	row.rv = str("resourceVersion")
	if labels, ok := md["labels"].(map[string]any); ok {
		row.Labels = make(map[string]string, len(labels))
		for k, v := range labels {
			if s, ok := v.(string); ok {
				row.Labels[k] = s
			}
		}
	}
	if owners, ok := md["ownerReferences"].([]any); ok {
		for _, o := range owners {
			m, ok := o.(map[string]any)
			if !ok {
				continue
			}
			ref := OwnerRef{}
			ref.APIVersion, _ = m["apiVersion"].(string)
			ref.Kind, _ = m["kind"].(string)
			ref.Name, _ = m["name"].(string)
			ref.UID, _ = m["uid"].(string)
			ref.Controller, _ = m["controller"].(bool)
			row.Owners = append(row.Owners, ref)
		}
	}
}

// fieldManagers reads metadata.managedFields: who owns each label and each
// annotation. An entry lists the fields of its manager as a tree of keys:
//
//	{"f:metadata": {"f:labels": {".": {}, "f:app": {}}}}
//
// Here the manager owns the label "app". The key "." is the map itself.
// The result has only the managers that own a label or an annotation. It
// is nil if there is none.
func fieldManagers(obj map[string]any) *Managed {
	md, _ := obj["metadata"].(map[string]any)
	entries, _ := md["managedFields"].([]any)
	out := &Managed{}
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		fields, _ := entry["fieldsV1"].(map[string]any)
		meta, _ := fields["f:metadata"].(map[string]any)
		idx := -1
		collect := func(group string, into *map[string][]int) {
			keys, _ := meta[group].(map[string]any)
			for k := range keys {
				name, ok := strings.CutPrefix(k, "f:")
				if !ok {
					continue
				}
				if idx < 0 {
					fm := FieldManager{}
					fm.Manager, _ = entry["manager"].(string)
					fm.Operation, _ = entry["operation"].(string)
					fm.Subresource, _ = entry["subresource"].(string)
					fm.Time, _ = entry["time"].(string)
					out.Managers = append(out.Managers, fm)
					idx = len(out.Managers) - 1
				}
				if *into == nil {
					*into = map[string][]int{}
				}
				(*into)[name] = append((*into)[name], idx)
			}
		}
		collect("f:labels", &out.Labels)
		collect("f:annotations", &out.Annotations)
	}
	if len(out.Managers) == 0 {
		return nil
	}
	return out
}

// cleanObject removes managedFields, which are long (the page of an object
// shows a summary of them, see fieldManagers), and masks Secret values
// unless reveal is true.
func cleanObject(obj map[string]any, reveal bool) {
	if md, ok := obj["metadata"].(map[string]any); ok {
		delete(md, "managedFields")
		if ann, ok := md["annotations"].(map[string]any); ok && !reveal {
			if _, ok := ann["kubectl.kubernetes.io/last-applied-configuration"]; ok && obj["kind"] == "Secret" {
				ann["kubectl.kubernetes.io/last-applied-configuration"] = "(hidden: can contain secret values)"
			}
		}
	}
	if obj["kind"] == "Secret" && !reveal {
		for _, f := range []string{"data", "stringData"} {
			if d, ok := obj[f].(map[string]any); ok {
				for k := range d {
					d[k] = "••••••••"
				}
			}
		}
	}
}

// Subscribe lists the objects of one kind and then sends changes as "sub"
// events until Unsubscribe.
//
// It returns after the first page of the list, so that a long list shows
// its first rows at once. The other pages follow as "sub" events.
func (a *App) Subscribe(req TableRequest) (*SubResult, error) {
	cl, err := a.cluster(req.Context)
	if err != nil {
		return nil, err
	}
	k, err := cl.kind(req.Key)
	if err != nil {
		return nil, err
	}
	lctx, lcancel := withTimeout(45 * time.Second)
	t, cont, err := cl.listPage(lctx, k, req, "")
	lcancel()
	if err != nil {
		return nil, errors.New(apiErrorText(err))
	}
	id := a.newID("s")
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.subs[id] = &subscription{context: req.Context, cancel: cancel}
	a.mu.Unlock()
	go a.runWatch(ctx, id, cl, k, req, t.rv, cont, len(t.Rows))
	return &SubResult{ID: id, Table: t, Partial: cont != ""}, nil
}

// Unsubscribe stops a subscription.
func (a *App) Unsubscribe(id string) {
	a.mu.Lock()
	if s, ok := a.subs[id]; ok {
		s.cancel()
		delete(a.subs, id)
	}
	a.mu.Unlock()
}

type deltaBuffer struct {
	mu      sync.Mutex
	upserts map[string]Row
	order   []string
	deletes map[string]bool
}

func (d *deltaBuffer) upsert(r Row) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.upserts[r.UID]; !ok {
		d.order = append(d.order, r.UID)
	}
	d.upserts[r.UID] = r
	delete(d.deletes, r.UID)
}

func (d *deltaBuffer) remove(uid string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.upserts, uid)
	d.deletes[uid] = true
}

func (d *deltaBuffer) take() ([]Row, []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ups []Row
	for _, uid := range d.order {
		if r, ok := d.upserts[uid]; ok {
			ups = append(ups, r)
		}
	}
	var dels []string
	for uid := range d.deletes {
		dels = append(dels, uid)
	}
	d.upserts = map[string]Row{}
	d.order = nil
	d.deletes = map[string]bool{}
	return ups, dels
}

var errGone = errors.New("resource version too old")

// flushInterval is the time between two batches of changes for the UI.
const flushInterval = 120 * time.Millisecond

func (a *App) runWatch(ctx context.Context, id string, cl *Cluster, k Kind, req TableRequest, rv, cont string, have int) {
	buf := &deltaBuffer{upserts: map[string]Row{}, deletes: map[string]bool{}}
	// Changes go to the UI in batches, so that a burst of events (for
	// example a rollout) costs one render, not hundreds. The lock keeps the
	// batches in order when two goroutines flush.
	var sendMu sync.Mutex
	flush := func() {
		sendMu.Lock()
		defer sendMu.Unlock()
		ups, dels := buf.take()
		if len(ups) > 0 || len(dels) > 0 {
			a.emit("sub", SubEvent{ID: id, Upserts: ups, Deletes: dels})
		}
	}
	go func() {
		t := time.NewTicker(flushInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				flush()
			}
		}
	}()

	// The other pages of the first list. All pages show the same moment of
	// the cluster, so the watch can start from the version of the first one.
	if cont != "" {
		more, err := cl.listRest(ctx, k, req, cont, have, buf)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// For example the token for the next page is too old. List again
			// from the start and replace all rows.
			rv = ""
		} else {
			flush()
			a.emit("sub", SubEvent{ID: id, Complete: true, Truncated: more})
		}
	}

	// The UI shows that the watch is down until it gets the status "live".
	// A watch in a quiet cluster can have no change for hours, so the open
	// connection must send the status, not the next change.
	down := false
	opened := func() {
		if down {
			down = false
			a.emit("sub", SubEvent{ID: id, Status: "live"})
		}
	}

	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		var newRV string
		var err error
		if rv != "" {
			newRV, err = cl.watchOnce(ctx, k, req, rv, buf, opened)
			if ctx.Err() != nil {
				return
			}
			if newRV != "" {
				rv = newRV
			}
		}
		if errors.Is(err, errGone) {
			// The watch fell too far behind, so this version is of no use. If
			// the list below fails, the next try must list again. A watch from
			// the old version would open, look connected, and fail at once.
			rv = ""
		}
		if rv == "" {
			// List again and replace all rows.
			lctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			t, lerr := cl.listTable(lctx, req)
			cancel()
			if lerr == nil {
				sendMu.Lock()
				buf.take()
				rv = t.rv
				down = false
				a.emit("sub", SubEvent{ID: id, Reset: t, Status: "live", Complete: true})
				sendMu.Unlock()
				backoff = time.Second
				continue
			}
			err = lerr
		}
		if err != nil {
			down = true
			a.emit("sub", SubEvent{ID: id, Status: "reconnecting", Error: friendlyError(err)})
			if time.Since(started) > time.Minute {
				backoff = time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
	}
}

// listRest reads the pages after the first one and puts their rows in buf.
// It stops at maxRows rows. It returns true if the cluster has more objects
// than that.
func (cl *Cluster) listRest(ctx context.Context, k Kind, req TableRequest, cont string, have int, buf *deltaBuffer) (bool, error) {
	for cont != "" && have < maxRows {
		pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		page, next, err := cl.listPage(pctx, k, req, cont)
		cancel()
		if err != nil {
			return false, err
		}
		for _, r := range page.Rows {
			buf.upsert(r)
		}
		have += len(page.Rows)
		cont = next
	}
	return cont != "", nil
}

type watchEvent struct {
	Type   string          `json:"type"`
	Object json.RawMessage `json:"object"`
}

// watchOnce runs one watch request until the server closes it. It returns
// the last resource version it saw. It calls opened when the server accepts
// the request.
func (cl *Cluster) watchOnce(ctx context.Context, k Kind, req TableRequest, rv string, buf *deltaBuffer, opened func()) (string, error) {
	_, stream, err := cl.tableRequest(ctx, k, req, true, rv, "")
	if err != nil {
		if apierrors.IsGone(err) || apierrors.IsResourceExpired(err) {
			return "", errGone
		}
		return "", err
	}
	defer stream.Close()
	opened()
	dec := json.NewDecoder(stream)
	last := ""
	for {
		var ev watchEvent
		if err := dec.Decode(&ev); err != nil {
			if err == io.EOF || ctx.Err() != nil {
				return last, nil
			}
			return last, err
		}
		switch ev.Type {
		case "ERROR":
			var st metav1.Status
			_ = json.Unmarshal(ev.Object, &st)
			if st.Code == http.StatusGone || st.Reason == metav1.StatusReasonExpired || st.Reason == metav1.StatusReasonGone {
				return "", errGone
			}
			return last, errors.New(st.Message)
		case "BOOKMARK":
			// A bookmark has no change, only the current version. A watch
			// with few changes (a small namespace, a selector) thus stays
			// current. Without this, the next connection starts at an old
			// version, the server answers "410 Gone", and all objects must
			// be listed again.
			var bm struct {
				Metadata struct {
					ResourceVersion string `json:"resourceVersion"`
				} `json:"metadata"`
			}
			if json.Unmarshal(ev.Object, &bm) == nil && bm.Metadata.ResourceVersion != "" {
				last = bm.Metadata.ResourceVersion
			}
			continue
		}
		var t metav1.Table
		if err := json.Unmarshal(ev.Object, &t); err != nil {
			continue
		}
		for _, r := range t.Rows {
			row := convertRow(r, req)
			if row.rv != "" {
				last = row.rv
			}
			if ev.Type == "DELETED" {
				buf.remove(row.UID)
			} else {
				buf.upsert(row)
			}
		}
	}
}

// GetYAML returns one object as YAML. Secrets stay masked unless reveal is
// true.
func (a *App) GetYAML(ctxName, key, namespace, name string, reveal bool) (string, error) {
	cl, err := a.cluster(ctxName)
	if err != nil {
		return "", err
	}
	k, err := cl.kind(key)
	if err != nil {
		return "", err
	}
	ctx, cancel := withTimeout(20 * time.Second)
	defer cancel()
	var obj map[string]any
	ri := cl.dyn.Resource(k.gvr())
	if k.Namespaced {
		u, err := ri.Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return "", errors.New(apiErrorText(err))
		}
		obj = u.Object
	} else {
		u, err := ri.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return "", errors.New(apiErrorText(err))
		}
		obj = u.Object
	}
	cleanObject(obj, reveal)
	b, err := yaml.Marshal(obj)
	return string(b), err
}
