package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"warigari/internal/domain"
)

type approvedJobContextKey struct{}

func requireApprovedJob(ctx context.Context, required bool) error {
	if _, approved := ctx.Value(approvedJobContextKey{}).(string); required && !approved {
		return domain.Fail("JOB_REQUIRED", "Submit the reviewed action as an approved job. For a saved CLI plan, use job submit PLAN_ID --yes --wait.")
	}
	return nil
}

// ApprovedJob records intake separately from the existing operation journals.
type ApprovedJob struct {
	ID      string          `json:"id"`
	State   string          `json:"state"`
	Created string          `json:"createdAt"`
	Intent  json.RawMessage `json:"intent"`
	Result  json.RawMessage `json:"result,omitempty"`
}

const (
	approvedJobs          = "approved-jobs"
	approvedJobWorkerLock = ".approved-job-worker.lock"
)

func (s *Store) readApprovedJob(root *os.Root, id string) (ApprovedJob, error) {
	var job ApprovedJob
	if !requestFile.MatchString(id + ".json") {
		return job, domain.Fail("INVALID_ARGUMENT", "Select an approved job ID.")
	}
	if root == nil {
		return job, domain.Fail("RESOURCE_NOT_FOUND", "The approved job was not found.")
	}
	info, err := root.Lstat(approvedJobs)
	if errors.Is(err, os.ErrNotExist) {
		return job, domain.Fail("RESOURCE_NOT_FOUND", "The approved job was not found.")
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return job, domain.Fail("IO_FAILED", "The approved job directory cannot be read.")
	}
	data, err := read(root, approvedJobs+"/"+id+".json")
	if errors.Is(err, os.ErrNotExist) {
		return job, domain.Fail("RESOURCE_NOT_FOUND", "The approved job was not found.")
	}
	if err != nil {
		return job, err
	}
	if err = s.checkDocument("approved-job", data); err != nil {
		return job, err
	}
	if json.Unmarshal(data, &job) != nil || job.ID != id {
		return job, domain.Fail("SCHEMA_INVALID", "The approved job does not match its saved identity.")
	}
	return job, nil
}

func (s *Store) saveApprovedJob(root *os.Root, job ApprovedJob) error {
	data, err := domain.Encode(job)
	if err != nil {
		return err
	}
	if err := s.checkDocument("approved-job", data); err != nil {
		return err
	}
	return atomic(root, approvedJobs+"/"+job.ID+".json", data)
}

func (s *Store) SubmitApprovedJob(ctx context.Context, id string, intent json.RawMessage) (ApprovedJob, error) {
	var job ApprovedJob
	err := s.locked(ctx, true, func(root *os.Root) error {
		existing, err := s.readApprovedJob(root, id)
		if err == nil {
			if domain.Hash(existing.Intent) != domain.Hash(intent) {
				return domain.Fail("REQUEST_ID_REUSED", "This job ID already has a different approved intent.")
			}
			job = existing
			return nil
		}
		var fault *domain.Fault
		if !errors.As(err, &fault) || fault.Code != "RESOURCE_NOT_FOUND" {
			return err
		}
		job = ApprovedJob{ID: id, State: "queued", Created: time.Now().UTC().Format(time.RFC3339Nano), Intent: intent}
		if err := directory(root, approvedJobs); err != nil {
			return err
		}
		return s.saveApprovedJob(root, job)
	})
	return job, err
}

func (s *Store) ApprovedJob(ctx context.Context, id string) (ApprovedJob, error) {
	var job ApprovedJob
	err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		job, err = s.readApprovedJob(root, id)
		return err
	})
	if err != nil || job.State != "running" {
		return job, err
	}
	// A running record without a worker is an interrupted operation. Probe the
	// worker lock without making an active job's status reads wait for it.
	var workerIdle bool
	err = s.withStoreLockWait(ctx, false, approvedJobWorkerLock, 0, func(_ *os.Root) error {
		workerIdle = true
		return s.locked(ctx, true, func(root *os.Root) error {
			current, err := s.readApprovedJob(root, id)
			if err != nil {
				return err
			}
			if current.State == "running" {
				current.State = "interrupted"
				if err := s.saveApprovedJob(root, current); err != nil {
					return err
				}
			}
			job = current
			return nil
		})
	})
	var fault *domain.Fault
	if !workerIdle && errors.As(err, &fault) && fault.Code == "STATE_LOCKED" {
		return job, nil
	}
	return job, err
}

// RunApprovedJob holds a dedicated worker lock, never the metadata lock, during
// execution. After a crash a running record is evidence to inspect, not a retry.
func (s *Store) RunApprovedJob(ctx context.Context, id string, run func(context.Context, ApprovedJob) (json.RawMessage, error)) (ApprovedJob, error) {
	var job ApprovedJob
	err := s.withStoreLock(ctx, false, approvedJobWorkerLock, func(workerRoot *os.Root) error {
		if workerRoot == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The approved job was not found.")
		}
		err := s.locked(ctx, true, func(root *os.Root) error {
			var err error
			job, err = s.readApprovedJob(root, id)
			if err != nil {
				return err
			}
			switch job.State {
			case "queued":
				job.State = "running"
			case "running":
				job.State = "interrupted"
			default:
				return nil
			}
			return s.saveApprovedJob(root, job)
		})
		if err != nil || job.State != "running" {
			return err
		}
		result, err := run(context.WithValue(ctx, approvedJobContextKey{}, job.ID), job)
		if err != nil {
			return err
		}
		return s.locked(context.WithoutCancel(ctx), true, func(root *os.Root) error {
			job.State, job.Result = "completed", result
			return s.saveApprovedJob(root, job)
		})
	})
	return job, err
}
