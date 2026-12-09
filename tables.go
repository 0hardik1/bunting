package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	Object    map[string]any    `json:"object,omitempty"`
	YAML      string            `json:"yaml,omitempty"`
	rv        string
}

type TableResult struct {
	Context   string   `json:"context"`
	Key       string   `json:"key"`
	Namespace string   `json:"namespace"`
	Columns   []Column `json:"columns"`
	Rows      []Row    `json:"rows"`
	rv        string
}

// SubEvent is sent with the "sub" event name. Reset replaces all rows.
type SubEvent struct {
	ID      string       `json:"id"`
	Reset   *TableResult `json:"reset,omitempty"`
	Upserts []Row        `json:"upserts,omitempty"`
	Deletes []string     `json:"deletes,omitempty"`
	Status  string       `json:"status,omitempty"`
	Error   string       `json:"error,omitempty"`
}

// SubResult is returned by Subscribe.
type SubResult struct {
	ID    string       `json:"id"`
	Table *TableResult `json:"table"`
}

type subscription struct {
	context string
	cancel  context.CancelFunc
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
		r = r.Param("watch", "true")
		if rv != "" {
			r = r.Param("resourceVersion", rv)
		}
		s, err := r.Stream(ctx)
		return nil, s, err
	}
	r = r.Param("limit", "500")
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

const maxRows = 20000

func (cl *Cluster) listTable(ctx context.Context, req TableRequest) (*TableResult, error) {
	k, err := cl.kind(req.Key)
	if err != nil {
		return nil, err
	}
	res := &TableResult{Context: req.Context, Key: req.Key, Namespace: req.Namespace, Rows: []Row{}}
	cont := ""
	for {
		b, _, err := cl.tableRequest(ctx, k, req, false, "", cont)
		if err != nil {
			return nil, errors.New(apiErrorText(err))
		}
		var t metav1.Table
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("the server did not return a table: %v", err)
		}
		if res.Columns == nil {
			res.Columns = convertColumns(t.ColumnDefinitions)
		}
		for _, r := range t.Rows {
			res.Rows = append(res.Rows, convertRow(r, req))
		}
		res.rv = t.ResourceVersion
		cont = t.Continue
		if cont == "" || len(res.Rows) >= maxRows {
			break
		}
	}
	if res.Columns == nil {
		res.Columns = []Column{}
	}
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

func convertRow(r metav1.TableRow, req TableRequest) Row {
	cells := make([]any, len(r.Cells))
	copy(cells, r.Cells)
	row := Row{Cells: cells}
	raw := r.Object.Raw
	if len(raw) == 0 {
		return row
	}
	var ro rowObject
	if err := json.Unmarshal(raw, &ro); err == nil {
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
	if row.UID == "" {
		row.UID = row.Namespace + "/" + row.Name
	}
	if req.IncludeObject {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err == nil {
			cleanObject(obj, req.Reveal)
			row.Object = obj
			if req.YAML {
				if y, err := yaml.Marshal(obj); err == nil {
					row.YAML = string(y)
				}
			}
		}
	}
	return row
}

// cleanObject removes managedFields, which are long and rarely useful, and
// masks Secret values unless reveal is true.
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
func (a *App) Subscribe(req TableRequest) (*SubResult, error) {
	cl, err := a.cluster(req.Context)
	if err != nil {
		return nil, err
	}
	lctx, lcancel := withTimeout(45 * time.Second)
	t, err := cl.listTable(lctx, req)
	lcancel()
	if err != nil {
		return nil, err
	}
	id := a.newID("s")
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	a.subs[id] = &subscription{context: req.Context, cancel: cancel}
	a.mu.Unlock()
	go a.runWatch(ctx, id, cl, req, t.rv)
	return &SubResult{ID: id, Table: t}, nil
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

func (a *App) runWatch(ctx context.Context, id string, cl *Cluster, req TableRequest, rv string) {
	buf := &deltaBuffer{upserts: map[string]Row{}, deletes: map[string]bool{}}
	// Changes go to the UI in batches, so that a burst of events (for
	// example a rollout) costs one render, not hundreds.
	go func() {
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				ups, dels := buf.take()
				if len(ups) > 0 || len(dels) > 0 {
					a.emit("sub", SubEvent{ID: id, Upserts: ups, Deletes: dels})
				}
			}
		}
	}()

	backoff := time.Second
	k, err := cl.kind(req.Key)
	if err != nil {
		return
	}
	for ctx.Err() == nil {
		started := time.Now()
		newRV, err := cl.watchOnce(ctx, k, req, rv, buf)
		if ctx.Err() != nil {
			return
		}
		if newRV != "" {
			rv = newRV
		}
		if errors.Is(err, errGone) || rv == "" {
			// The watch fell too far behind. List again and replace all rows.
			lctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			t, lerr := cl.listTable(lctx, req)
			cancel()
			if lerr == nil {
				buf.take()
				rv = t.rv
				a.emit("sub", SubEvent{ID: id, Reset: t, Status: "live"})
				backoff = time.Second
				continue
			}
			err = lerr
		}
		if err != nil {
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

type watchEvent struct {
	Type   string          `json:"type"`
	Object json.RawMessage `json:"object"`
}

// watchOnce runs one watch request until the server closes it. It returns
// the last resource version it saw.
func (cl *Cluster) watchOnce(ctx context.Context, k Kind, req TableRequest, rv string, buf *deltaBuffer) (string, error) {
	_, stream, err := cl.tableRequest(ctx, k, req, true, rv, "")
	if err != nil {
		if apierrors.IsGone(err) || apierrors.IsResourceExpired(err) {
			return "", errGone
		}
		return "", err
	}
	defer stream.Close()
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
