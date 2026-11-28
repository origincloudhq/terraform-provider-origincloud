package provider

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	secretmanagerv1beta1 "go.origincloud.eu/sdk/secretmanager/v1beta1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// maxPayload is the largest payload a version holds, 64 KiB.
const maxPayload = 64 * 1024

// versionName returns the name of the nth version of the secret.
func versionName(secret string, n int) string { return secret + "/versions/" + strconv.Itoa(n) }

// versionCount returns how many versions the secret has had, destroyed ones
// included: numbers are never reused.
func (f *fakeSecretManager) versionCount(secret string) int {
	n := 0
	for name := range f.versions {
		if strings.HasPrefix(name, secret+"/versions/") {
			n++
		}
	}
	return n
}

// payload returns what the version name holds, and whether it is held: a
// destroyed version holds nothing.
func (f *fakeSecretManager) payload(name string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.payloads[name]
	return p, ok
}

// versionState returns the state of the version name.
func (f *fakeSecretManager) versionState(name string) secretmanagerv1beta1.SecretVersion_State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.versions[name].GetState()
}

// versionNames returns the names of the versions the API holds for the
// secret, in order of their numbers.
func (f *fakeSecretManager) versionNames(secret string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for name := range f.versions {
		if strings.HasPrefix(name, secret+"/versions/") {
			names = append(names, name)
		}
	}
	// versions/2 before versions/10.
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) })
	return names
}

// activeSecret returns the secret name, or answers why a version can't be
// added to or read from it.
func (f *fakeSecretManager) activeSecret(w http.ResponseWriter, name string) bool {
	secret, ok := f.secrets[name]
	switch {
	case !ok:
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
	case secret.GetState() == secretmanagerv1beta1.Secret_DELETED:
		writeError(w, http.StatusConflict, "CONFLICT", name+" is deleted: restore it first")
	default:
		return true
	}
	return false
}

func (f *fakeSecretManager) addVersion(w http.ResponseWriter, secret string, body []byte) {
	if !f.activeSecret(w, secret) {
		return
	}
	var req secretmanagerv1beta1.AddSecretVersionRequest
	if err := protojson.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return
	}
	data := req.GetPayload().GetData()
	if len(data) == 0 || len(data) > maxPayload {
		writeError(w, http.StatusBadRequest, "BAD_REQUEST", fmt.Sprintf("the payload is %d bytes, not 1 to %d", len(data), maxPayload))
		return
	}
	n := f.versionCount(secret) + 1
	version := &secretmanagerv1beta1.SecretVersion{
		Name:       versionName(secret, n),
		State:      secretmanagerv1beta1.SecretVersion_ENABLED,
		CreateTime: timestamppb.New(time.Date(2026, 11, 3, 8, n, 0, 0, time.UTC)),
	}
	f.versions[version.Name] = version
	f.payloads[version.Name] = data
	writeMessage(w, version)
}

func (f *fakeSecretManager) listVersions(w http.ResponseWriter, r *http.Request, secret string) {
	if !f.activeSecret(w, secret) {
		return
	}
	show := r.URL.Query().Get("showDeleted") == "true"
	items, next := page(f.versions, secret+"/versions/", r, func(p *secretmanagerv1beta1.SecretVersion) bool {
		return show || p.GetState() != secretmanagerv1beta1.SecretVersion_DELETED
	})
	writeMessage(w, &secretmanagerv1beta1.ListSecretVersionsResponse{SecretVersions: items, NextPageToken: next})
}

// resolve returns the name of a version, where `latest` is the newest
// enabled one; "" when there is none.
func (f *fakeSecretManager) resolve(name string) string {
	secret, last, _ := strings.Cut(name, "/versions/")
	if last != "latest" {
		return name
	}
	for n := f.versionCount(secret); n > 0; n-- {
		if v := f.versions[versionName(secret, n)]; v.GetState() == secretmanagerv1beta1.SecretVersion_ENABLED {
			return v.GetName()
		}
	}
	return ""
}

// version serves one version: its get, and the :access, :disable, :enable and
// :destroy methods.
func (f *fakeSecretManager) version(w http.ResponseWriter, r *http.Request, path string) {
	name, method, _ := strings.Cut(path, ":")
	secret, _, _ := strings.Cut(name, "/versions/")
	if !f.activeSecret(w, secret) {
		return
	}
	resolved := f.resolve(name)
	version, ok := f.versions[resolved]
	if !ok {
		writeError(w, http.StatusNotFound, "NOT_FOUND", name+" doesn't exist")
		return
	}
	switch {
	case method == "" && r.Method == http.MethodGet:
		writeMessage(w, version)
	case method == "access" && r.Method == http.MethodGet:
		if version.GetState() != secretmanagerv1beta1.SecretVersion_ENABLED {
			writeError(w, http.StatusConflict, "CONFLICT", resolved+" is "+version.GetState().String())
			return
		}
		writeMessage(w, &secretmanagerv1beta1.AccessSecretVersionResponse{
			SecretVersion: "//secretmanager.origincloudapis.eu/" + resolved,
			Payload:       &secretmanagerv1beta1.SecretPayload{Data: f.payloads[resolved]},
		})
	case method == "disable" && r.Method == http.MethodPost, method == "enable" && r.Method == http.MethodPost:
		if version.GetState() == secretmanagerv1beta1.SecretVersion_DELETED {
			writeError(w, http.StatusConflict, "CONFLICT", resolved+" is destroyed")
			return
		}
		version.State = secretmanagerv1beta1.SecretVersion_DISABLED
		if method == "enable" {
			version.State = secretmanagerv1beta1.SecretVersion_ENABLED
		}
		writeMessage(w, version)
	case method == "destroy" && r.Method == http.MethodPost:
		// Destroying a destroyed version succeeds and changes nothing.
		if version.GetState() != secretmanagerv1beta1.SecretVersion_DELETED {
			version.State = secretmanagerv1beta1.SecretVersion_DELETED
			version.DestroyTime = timestamppb.New(time.Date(2026, 11, 4, 8, 0, 0, 0, time.UTC))
			delete(f.payloads, resolved)
		}
		writeMessage(w, version)
	default:
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.Method+" "+r.URL.Path+" isn't served")
	}
}
