package task

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/Jeffery-source/agent-runtime/internal/event"
	"github.com/google/uuid"
)

const (
	defaultWorkers   = 4
	defaultQueueSize = 128
)

type Executor interface {
	Execute(
		ctx context.Context,
		taskID string,
	) (*Task, error)
}

type TaskService interface {
	Create(
		agentID string,
		sessionID string,
		input string,
	) (*Task, error)

	Get(
		taskID string,
	) (*Task, error)

	// List 返回全部任务，供 Web Console 等调用方展示任务列表。
	List() []*Task

	Execute(
		ctx context.Context,
		taskID string,
	) (*Task, error)

	Submit(
		ctx context.Context,
		agentID string,
		sessionID string,
		input string,
	) (*Task, error)

	Cancel(
		taskID string,
	) error

	Events(taskID string) (<-chan event.Event, error)
}

type Service struct {
	tasks    *Manager
	executor Executor

	mu      sync.Mutex
	running map[string]context.CancelFunc

	queueMu sync.Mutex
	closed  bool
	queue   chan *Task
	workers int
	wg      sync.WaitGroup
}

var _ TaskService = (*Service)(nil)

func NewService(
	tasks *Manager,
	executor Executor,
) *Service {
	return NewServiceWithPool(
		tasks,
		executor,
		defaultWorkers,
		defaultQueueSize,
	)
}

// NewServiceWithPool 构造带固定大小 Worker 池与有界队列的任务服务。
func NewServiceWithPool(
	tasks *Manager,
	executor Executor,
	workers int,
	queueSize int,
) *Service {

	if workers <= 0 {
		workers = defaultWorkers
	}
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}

	s := &Service{
		tasks:    tasks,
		executor: executor,
		running:  make(map[string]context.CancelFunc),
		queue:    make(chan *Task, queueSize),
		workers:  workers,
	}

	s.start()

	return s
}

func (s *Service) start() {
	for i := 0; i < s.workers; i++ {
		s.wg.Add(1)
		go s.worker()
	}
}

// Shutdown 关闭任务队列并等待所有 Worker 退出。
func (s *Service) Shutdown() {
	s.queueMu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.queueMu.Unlock()
	s.wg.Wait()
}

func (s *Service) worker() {
	defer s.wg.Done()

	for task := range s.queue {
		s.executeTask(task)
	}
}

// executeTask 用独立生命周期执行一个任务，并把取消函数登记到 running。
func (s *Service) executeTask(task *Task) {
	taskCtx, cancel := context.WithCancel(context.Background())

	s.mu.Lock()
	s.running[task.ID] = cancel
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.running, task.ID)
		s.mu.Unlock()

		cancel()
	}()

	_, _ = s.executor.Execute(taskCtx, task.ID)
}

func (s *Service) Create(
	agentID string,
	sessionID string,
	input string,
) (*Task, error) {
	if err := s.validateTask(agentID, sessionID, input); err != nil {
		return nil, err
	}
	return s.tasks.Create(uuid.NewString(), agentID, sessionID, input)
}

func (s *Service) validateTask(agentID, sessionID, input string) error {
	if s.tasks == nil {
		return errors.New("task manager is nil")
	}

	if agentID == "" {
		return errors.New("agent ID is empty")
	}

	if sessionID == "" {
		return errors.New("session ID is empty")
	}

	if input == "" {
		return errors.New("input is empty")
	}
	return nil
}

func (s *Service) Get(
	taskID string,
) (*Task, error) {

	if s.tasks == nil {
		return nil, errors.New("task manager is nil")
	}

	if taskID == "" {
		return nil, errors.New("task ID is empty")
	}

	result, err := s.tasks.Get(taskID)
	if err != nil {
		return nil, fmt.Errorf(
			"get task: %w",
			err,
		)
	}

	return result, nil
}

// List 返回全部任务，最新的排在前面，便于调用方直接展示。
func (s *Service) List() []*Task {

	if s.tasks == nil {
		return []*Task{}
	}

	items := s.tasks.List()

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID < items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})

	return items
}

func (s *Service) Events(
	taskID string,
) (<-chan event.Event, error) {

	if s.tasks == nil {
		return nil, errors.New("task manager is nil")
	}

	if taskID == "" {
		return nil, errors.New("task ID is empty")
	}

	task, err := s.tasks.Get(taskID)
	if err != nil {
		return nil, fmt.Errorf(
			"get task: %w",
			err,
		)
	}

	return task.Events, nil
}

func (s *Service) Execute(
	ctx context.Context,
	taskID string,
) (*Task, error) {

	if s.tasks == nil {
		return nil, errors.New("task manager is nil")
	}

	if s.executor == nil {
		return nil, errors.New("task executor is nil")
	}

	if taskID == "" {
		return nil, errors.New("task ID is empty")
	}

	currentTask, err := s.tasks.Get(taskID)
	if err != nil {
		return nil, fmt.Errorf(
			"get task: %w",
			err,
		)
	}

	if currentTask.Status != StatusPending {
		return nil, fmt.Errorf(
			"%w: task %q cannot execute from status %s",
			ErrInvalidStatusTransition,
			taskID,
			currentTask.Status,
		)
	}

	execCtx, cancel := context.WithCancel(ctx)

	s.mu.Lock()

	if _, exists := s.running[taskID]; exists {
		s.mu.Unlock()

		cancel()

		return nil, fmt.Errorf(
			"task %q is already running",
			taskID,
		)
	}

	s.running[taskID] = cancel

	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.running, taskID)
		s.mu.Unlock()

		cancel()
	}()

	result, err := s.executor.Execute(
		execCtx,
		taskID,
	)

	if err != nil {
		return nil, err
	}

	if result == nil {
		return nil, errors.New(
			"executor returned nil task",
		)
	}

	return result, nil
}

func (s *Service) Submit(
	ctx context.Context,
	agentID string,
	sessionID string,
	input string,
) (*Task, error) {

	if ctx == nil {
		return nil, errors.New("context is nil")
	}
	if err := s.validateTask(agentID, sessionID, input); err != nil {
		return nil, fmt.Errorf("create task: %w", err)
	}
	if s.executor == nil {
		return nil, errors.New("task executor is nil")
	}

	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.closed {
		return nil, ErrServiceClosed
	}
	// Submit 持锁期间只有 worker 能从队列取走任务，空位会保留到本次入队。
	if len(s.queue) == cap(s.queue) {
		return nil, ErrQueueFull
	}

	task, err := s.tasks.Create(
		uuid.NewString(),
		agentID,
		sessionID,
		input,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"create task: %w",
			err,
		)
	}

	s.queue <- task
	return task, nil
}

func (s *Service) Cancel(
	taskID string,
) error {

	if s.tasks == nil {
		return errors.New("task manager is nil")
	}

	if taskID == "" {
		return errors.New("task ID is empty")
	}

	_, err := s.tasks.Get(taskID)
	if err != nil {
		return fmt.Errorf(
			"get task: %w",
			err,
		)
	}

	s.mu.Lock()

	cancel, exists := s.running[taskID]

	s.mu.Unlock()

	if !exists {
		return fmt.Errorf(
			"task %q is not running",
			taskID,
		)
	}

	cancel()

	return nil
}
