package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	objectstoragev1beta1 "go.origincloud.eu/sdk/objectstorage/v1beta1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const bucketRegion = "projects/p-1/regions/eu-central1"

// fakeObjectStorage serves Object Storage's bucket API from memory, in the
// region eu-central1 of the project p-1. CreateBucket answers synchronously
// with the bucket, as the API does: DENIED to HMAC keys, not blocked, and
// without stored_bytes, object_count or usage_update_time until sample
// records a usage, as the API's sampling does a few minutes after the
// create. Its lists answer one item per page. DeleteBucket refuses a bucket
// that holds objects with FAILED_PRECONDITION, as the API does, and answers
// Empty otherwise. A bucket's name is taken while it exists: a create with
// it answers CONFLICT.
type fakeObjectStorage struct {
	*httptest.Server

	mu      sync.Mutex
	buckets map[string]*objectstoragev1beta1.Bucket
	// calls are the mutations received, such as
	// "POST projects/p-1/regions/eu-central1/buckets?bucketId=exports".
	calls []string
}

func newFakeObjectStorage(t *testing.T) *fakeObjectStorage {
	f := &fakeObjectStorage{buckets: map[string]*objectstoragev1beta1.Bucket{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeObjectStorage) mutations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// has says that the bucket name exists.
func (f *fakeObjectStorage) has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.buckets[name]
	return ok
}

// seedBucket creates a bucket outside Terraform, and returns its name.
func (f *fakeObjectStorage) seedBucket(id string, tags map[string]string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := newBucket(bucketRegion+"/buckets/"+id, tags)
	f.buckets[b.Name] = b
	return b.Name
}

// sample records the bucket name's usage, as the API's sampling does.
func (f *fakeObjectStorage) sample(name string, bytes, objects int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.buckets[name]
	b.StoredBytes, b.ObjectCount = proto.Int64(bytes), proto.Int64(objects)
	b.UsageUpdateTime = timestamppb.New(time.Date(2026, 11, 1, 12, 5, 0, 0, time.UTC))
}

func newBucket(name string, tags map[string]string) *objectstoragev1beta1.Bucket {
	created := timestamppb.New(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	return &objectstoragev1beta1.Bucket{
		Name:          name,
		Tags:          tags,
		HmacKeyAccess: objectstoragev1beta1.Bucket_DENIED,
		CreateTime:    created,
		UpdateTime:    created,
	}
}

func (f *fakeObjectStorage) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1beta1/")
	s := strings.Split(path, "/")
	if r.Method != http.MethodGet {
		call := r.Method + " " + path
		if id := r.URL.Query().Get("bucketId"); id != "" {
			call += "?bucketId=" + id
		}
		f.calls = append(f.calls, call)
	}
	body, _ := io.ReadAll(r.Body)

	// projects/{p}/regions/{r}/buckets...
	if len(s) < 5 || s[0] != "projects" || s[2] != "regions" || s[4] != "buckets" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
		return
	}
	switch {
	case len(s) == 5 && r.Method == http.MethodGet:
		items, next := page(f.buckets, path+"/", r, func(*objectstoragev1beta1.Bucket) bool { return true })
		writeMessage(w, &objectstoragev1beta1.ListBucketsResponse{Buckets: items, NextPageToken: next})
	case len(s) == 5 && r.Method == http.MethodPost:
		f.create(w, strings.Join(s[:4], "/"), r.URL.Query().Get("bucketId"), body)
	case len(s) == 6:
		f.bucket(w, r, path)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
	}
}

func (f *fakeObjectStorage) create(w http.ResponseWriter, parent, id string, body []byte) {
	given := new(objectstoragev1beta1.Bucket)
	if err := protojson.Unmarshal(body, given); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", "bucket_id is required")
		return
	}
	name := parent + "/buckets/" + id
	if _, ok := f.buckets[name]; ok {
		writeError(w, http.StatusConflict, "CONFLICT", "the name "+id+" is taken in the region")
		return
	}
	b := newBucket(name, given.GetTags())
	f.buckets[name] = b
	writeMessage(w, b)
}

func (f *fakeObjectStorage) bucket(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := f.buckets[name]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeMessage(w, b)
	case http.MethodDelete:
		if b.GetObjectCount() > 0 {
			writeError(w, http.StatusBadRequest, "FAILED_PRECONDITION", name+" isn't empty: delete its objects first")
			return
		}
		delete(f.buckets, name)
		writeMessage(w, &emptypb.Empty{})
	default:
		writeError(w, http.StatusMethodNotAllowed, "BAD_REQUEST", r.Method+" "+name+" isn't served")
	}
}
