package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

type backgroundJob struct {
	ID, Label, State, Error, Result, Kind, Token, Param string
	Started, Finished                                   time.Time
}

func (s *service) startResultJob(label, kind, token, param string, timeout time.Duration, work func(context.Context) (string, error)) backgroundJob {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	job := backgroundJob{ID: hex.EncodeToString(b), Label: label, Kind: kind, Token: token, Param: param, State: "running", Started: time.Now()}
	s.jobs.mu.Lock()
	if s.jobs.jobs == nil {
		s.jobs.jobs = map[string]backgroundJob{}
	}
	s.jobs.jobs[job.ID] = job
	s.jobs.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		result, err := work(ctx)
		s.jobs.mu.Lock()
		current := s.jobs.jobs[job.ID]
		current.State, current.Finished, current.Result = "done", time.Now(), result
		if err != nil {
			current.State, current.Error = "failed", err.Error()
		}
		s.jobs.jobs[job.ID] = current
		s.jobs.mu.Unlock()
	}()
	return job
}

type jobStore struct {
	mu   sync.RWMutex
	jobs map[string]backgroundJob
}

func (s *service) startJob(label string, timeout time.Duration, work func(context.Context) error) backgroundJob {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	job := backgroundJob{ID: hex.EncodeToString(b), Label: label, State: "running", Started: time.Now()}
	s.jobs.mu.Lock()
	if s.jobs.jobs == nil {
		s.jobs.jobs = map[string]backgroundJob{}
	}
	s.jobs.jobs[job.ID] = job
	s.jobs.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := work(ctx)
		s.jobs.mu.Lock()
		current := s.jobs.jobs[job.ID]
		current.State, current.Finished = "done", time.Now()
		if err != nil {
			current.State, current.Error = "failed", err.Error()
		}
		s.jobs.jobs[job.ID] = current
		s.jobs.mu.Unlock()
	}()
	return job
}

func (s *service) job(id string) (backgroundJob, bool) {
	s.jobs.mu.RLock()
	defer s.jobs.mu.RUnlock()
	job, ok := s.jobs.jobs[id]
	return job, ok
}
