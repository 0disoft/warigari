package httpui

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func (s *Server) approvedJob(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", "Use POST for approved job requests.")
		return
	}
	var raw json.RawMessage
	if !s.decode(w, r, &raw) {
		return
	}
	request, err := application.DecodeJobRequest(raw)
	if err != nil {
		failure := application.Failure(application.ID("req"), "SCHEMA_INVALID", "Provide a valid version 2 job request.")
		failure.APIVersion = 2
		s.write(w, http.StatusBadRequest, failure)
		return
	}
	action := request.Action
	if action == "run" {
		request.Action = "show"
	}
	result := s.app.DispatchJob(r.Context(), request)
	if result.OK && action == "run" {
		job := result.Data.(storage.ApprovedJob)
		if job.State == "queued" || job.State == "running" {
			select {
			case s.approvedJobQueue <- job.ID:
				result.Status = "accepted"
			default:
				result = application.Failure(request.RequestID, "STATE_LOCKED", "The job remains accepted. Start it again when the worker is available.")
				result.APIVersion = 2
			}
		}
	}
	if result.OK && result.Status == "accepted" {
		s.write(w, http.StatusAccepted, result)
		return
	}
	s.writeCommandResult(w, result)
}

func (s *Server) runApprovedJobs(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.approvedJobQueue:
			s.runApprovedJob(ctx, id)
		}
	}
}

func (s *Server) runApprovedJob(ctx context.Context, id string) {
	request := application.JobRequest{APIVersion: 2, RequestID: application.ID("req"), Action: "run", JobID: id}
	for ctx.Err() == nil {
		result := s.app.DispatchJob(ctx, request)
		if result.OK || len(result.Errors) == 0 {
			return
		}
		problem := result.Errors[0].Code
		_, recorded := result.Data.(storage.ApprovedJob)
		if problem != "STATE_LOCKED" || recorded {
			log.Printf("Approved job %s: %s", id, problem)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}
