package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/url"
	"sync"
	"time"
)

// TaskState 异步任务状态。
type TaskState string

const (
	TaskPending TaskState = "pending"
	TaskRunning TaskState = "running"
	TaskDone    TaskState = "done"
	TaskFailed  TaskState = "failed"
)

// Task 异步任务。
type Task struct {
	ID          string     `json:"task_id"`
	State       TaskState  `json:"state"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Result      *RunResult `json:"result,omitempty"`
	Error       string     `json:"error,omitempty"`
	CallbackURL string     `json:"-"`
}

// TaskStore 内存任务存储 + 后台执行 + 可选回调。
type TaskStore struct {
	exec    Executor
	ttl     time.Duration
	poster  *CallbackPoster
	mu      sync.RWMutex
	tasks   map[string]*Task
}

const defaultTaskTTL = 7 * 24 * time.Hour

// NewTaskStore 创建任务存储；ttl 为任务保留时长（从 UpdatedAt 起算，含终态），到期 GC。
func NewTaskStore(exec Executor, ttl time.Duration, poster *CallbackPoster) *TaskStore {
	if ttl <= 0 {
		ttl = defaultTaskTTL
	}
	s := &TaskStore{
		exec:   exec,
		ttl:    ttl,
		poster: poster,
		tasks:  make(map[string]*Task),
	}
	go s.gcLoop()
	return s
}

// Submit 入队并异步执行；req.CallbackURL 非空则终态推送。
func (s *TaskStore) Submit(req *RunRequest) (*Task, error) {
	now := time.Now()
	cb := ""
	if req != nil {
		cb = req.CallbackURL
	}
	t := &Task{
		ID:          newTaskID(),
		State:       TaskPending,
		CreatedAt:   now,
		UpdatedAt:   now,
		CallbackURL: cb,
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.mu.Unlock()

	go s.runTask(t.ID, req)
	return t, nil
}

func (s *TaskStore) runTask(id string, req *RunRequest) {
	s.update(id, func(t *Task) {
		t.State = TaskRunning
	})
	res, err := s.exec.Run(context.Background(), req)
	var callbackURL string
	s.update(id, func(t *Task) {
		t.UpdatedAt = time.Now()
		callbackURL = t.CallbackURL
		if err != nil {
			t.State = TaskFailed
			t.Error = err.Error()
			return
		}
		t.State = TaskDone
		t.Result = res
	})
	// 终态后再回调，不阻塞状态写入
	if callbackURL != "" && s.poster != nil {
		cp := s.snapshot(id)
		if cp != nil {
			go s.fireCallback(cp)
		}
	}
}

func (s *TaskStore) fireCallback(t *Task) {
	if t == nil || t.CallbackURL == "" || s.poster == nil {
		return
	}
	host := ""
	if u, err := url.Parse(t.CallbackURL); err == nil {
		host = u.Host
	}
	err := s.poster.Notify(context.Background(), t.CallbackURL, CallbackPayload{
		TaskID: t.ID,
		State:  string(t.State),
		Error:  t.Error,
		Result: t.Result,
	})
	if err != nil {
		log.Printf("sandbox callback failed task=%s host=%s err=%v", t.ID, host, err)
	}
}

func (s *TaskStore) snapshot(id string) *Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[id]
	if !ok {
		return nil
	}
	cp := *t
	if t.Result != nil {
		r := *t.Result
		cp.Result = &r
	}
	return &cp
}

// Get 查询任务。
func (s *TaskStore) Get(id string) (*Task, bool) {
	t := s.snapshot(id)
	if t == nil {
		return nil, false
	}
	return t, true
}

func (s *TaskStore) update(id string, fn func(*Task)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tasks[id]; ok {
		fn(t)
		t.UpdatedAt = time.Now()
	}
}

func newTaskID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *TaskStore) gcLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		deadline := time.Now().Add(-s.ttl)
		s.mu.Lock()
		for id, t := range s.tasks {
			if t.UpdatedAt.Before(deadline) {
				delete(s.tasks, id)
			}
		}
		s.mu.Unlock()
	}
}
