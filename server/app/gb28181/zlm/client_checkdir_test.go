package zlm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newCheckDirTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Client{baseURL: srv.URL + "/index/api", secret: "sec", http: srv.Client()}
}

func TestClientCheckDir_ParsesResult(t *testing.T) {
	var gotPath, gotCreate, gotSecret string
	c := newCheckDirTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Query().Get("path")
		gotCreate = r.URL.Query().Get("create")
		gotSecret = r.URL.Query().Get("secret")
		_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true,"path":"/data/snap","exists":true,"created":true,"is_dir":true,"writable":true,"under_exe_dir":false,"in_download_root":true,"reason":""}}`))
	})
	res, err := c.CheckDir(context.Background(), "/data/snap/", true)
	if err != nil {
		t.Fatalf("CheckDir 失败: %v", err)
	}
	if gotSecret != "sec" || gotPath != "/data/snap/" || gotCreate != "1" {
		t.Fatalf("请求参数不符合预期: secret=%q path=%q create=%q", gotSecret, gotPath, gotCreate)
	}
	if !res.OK || !res.Created || !res.InDownloadRoot || res.Path != "/data/snap" || res.Reason != "" {
		t.Fatalf("结果解析异常: %+v", res)
	}
}

func TestClientCheckDir_OldNode404IsUnsupported(t *testing.T) {
	c := newCheckDirTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	_, err := c.CheckDir(context.Background(), "/data/snap", true)
	if !errors.Is(err, ErrDirCheckUnsupported) {
		t.Fatalf("404 应归类为 ErrDirCheckUnsupported，实际: %v", err)
	}
}

func TestClientCheckDir_NonZeroCodeIsError(t *testing.T) {
	c := newCheckDirTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":-300,"msg":"missing path"}`))
	})
	if _, err := c.CheckDir(context.Background(), "", false); err == nil {
		t.Fatal("code=-300 应返回错误")
	}
}
