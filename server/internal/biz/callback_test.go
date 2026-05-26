package biz

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/secr/server/internal/data"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newCallbackTestUC(t *testing.T) (*CallbackDispatcher, *data.CallbackLogRepo) {
	t.Helper()
	d, err := data.NewForTest()
	require.NoError(t, err)
	repo := data.NewCallbackLogRepo(d)
	cb := NewCallbackDispatcher(repo)
	cb.baseDelay = 5 * time.Millisecond // 加速测试
	return cb, repo
}

// TC-CB-001: 空 URL 直接跳过；不会写库
func TestCallback_SkipEmptyURL(t *testing.T) {
	cb, repo := newCallbackTestUC(t)
	tk := &data.Task{TaskID: "t1", CallbackURL: ""}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t1"})
	logs, err := repo.ListByTask(context.Background(), "t1")
	require.NoError(t, err)
	assert.Empty(t, logs)
}

// TC-CB-002: 2xx 一次成功；写一条 succeeded
func TestCallback_Success_FirstTry(t *testing.T) {
	var count int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	cb, repo := newCallbackTestUC(t)
	tk := &data.Task{TaskID: "t1", CallbackURL: srv.URL}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t1", State: data.TaskStateSucceeded})

	assert.Equal(t, int32(1), atomic.LoadInt32(&count))
	logs, _ := repo.ListByTask(context.Background(), "t1")
	require.Len(t, logs, 1)
	assert.Equal(t, data.CallbackSucceeded, logs[0].Status)
	assert.Equal(t, int32(1), logs[0].Attempts)
	assert.Equal(t, int32(200), logs[0].HTTPStatus)
}

// TC-CB-003: 前两次 5xx，第三次 200 → 最终 succeeded，attempts=3
func TestCallback_RetryThenSuccess(t *testing.T) {
	var count int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := atomic.AddInt32(&count, 1)
		if c < 3 {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()

	cb, repo := newCallbackTestUC(t)
	tk := &data.Task{TaskID: "t2", CallbackURL: srv.URL}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t2"})

	assert.Equal(t, int32(3), atomic.LoadInt32(&count))
	logs, _ := repo.ListByTask(context.Background(), "t2")
	require.Len(t, logs, 1)
	assert.Equal(t, data.CallbackSucceeded, logs[0].Status)
	assert.Equal(t, int32(3), logs[0].Attempts)
}

// TC-CB-004: 3 次都失败 → failed，attempts=3
func TestCallback_AllFail(t *testing.T) {
	var count int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		w.WriteHeader(503)
	}))
	defer srv.Close()

	cb, repo := newCallbackTestUC(t)
	tk := &data.Task{TaskID: "t3", CallbackURL: srv.URL}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t3"})

	assert.Equal(t, int32(3), atomic.LoadInt32(&count))
	logs, _ := repo.ListByTask(context.Background(), "t3")
	require.Len(t, logs, 1)
	assert.Equal(t, data.CallbackFailed, logs[0].Status)
	assert.Equal(t, int32(3), logs[0].Attempts)
	assert.Equal(t, int32(503), logs[0].HTTPStatus)
}

// TC-CB-005: Bearer 鉴权 header 命中
func TestCallback_BearerAuth(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer srv.Close()

	cb, _ := newCallbackTestUC(t)
	tk := &data.Task{
		TaskID: "t4", CallbackURL: srv.URL,
		CallbackAuth: data.CallbackAuthBearer, CallbackCred: "abc.token",
	}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t4"})
	assert.Equal(t, "Bearer abc.token", got)
}

// TC-CB-006: Basic 鉴权 base64 命中
func TestCallback_BasicAuth(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(200)
	}))
	defer srv.Close()

	cb, _ := newCallbackTestUC(t)
	tk := &data.Task{
		TaskID: "t5", CallbackURL: srv.URL,
		CallbackAuth: data.CallbackAuthBasic, CallbackCred: "alice:pass",
	}
	cb.Send(context.Background(), tk, &CallbackPayload{TaskID: "t5"})

	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:pass"))
	assert.Equal(t, want, got)
}
