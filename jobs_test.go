package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBackgroundJobCompletes(t *testing.T) {
	s := &service{}
	job := s.startJob("test", time.Second, func(context.Context) error { return nil })
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		got, ok := s.job(job.ID)
		if ok && got.State == "done" {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job did not complete")
}

func TestBackgroundJobFailure(t *testing.T) {
	s := &service{}
	job := s.startJob("test", time.Second, func(context.Context) error { return errors.New("boom") })
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		got, _ := s.job(job.ID)
		if got.State == "failed" {
			if got.Error != "boom" {
				t.Fatalf("error = %q", got.Error)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job did not fail")
}
