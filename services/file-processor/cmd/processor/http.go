package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type processRequest struct {
	JobID       string `json:"job_id"`
	StoragePath string `json:"storage_path"`
}

func startInternalServer(ctx context.Context, pool *pgxpool.Pool, address, token, uploadsDir string) error {
	var processing sync.Map

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(response http.ResponseWriter, _ *http.Request) {
		writeJSON(response, http.StatusOK, map[string]string{"status": "ok", "service": "file-processor"})
	})
	mux.HandleFunc("POST /internal/jobs/process", func(response http.ResponseWriter, request *http.Request) {
		if token == "" || request.Header.Get("X-Internal-Token") != token {
			writeJSON(response, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		request.Body = http.MaxBytesReader(response, request.Body, 64<<10)
		var payload processRequest
		decoder := json.NewDecoder(request.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}
		payload.JobID = strings.TrimSpace(payload.JobID)
		payload.StoragePath = strings.TrimSpace(payload.StoragePath)
		if payload.JobID == "" || payload.StoragePath == "" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"error": "job_id and storage_path are required"})
			return
		}

		safePath, err := validateStoragePath(payload.StoragePath, uploadsDir)
		if err != nil {
			writeJSON(response, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		var status string
		var persistedPath string
		err = pool.QueryRow(ctx, `SELECT status::text, "storagePath" FROM "Job" WHERE id = $1`, payload.JobID).Scan(&status, &persistedPath)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			writeJSON(response, http.StatusServiceUnavailable, map[string]string{"error": "processor unavailable"})
			return
		}
		if err != nil {
			writeJSON(response, http.StatusNotFound, map[string]string{"error": "job not found"})
			return
		}
		if persistedPath != safePath {
			writeJSON(response, http.StatusBadRequest, map[string]string{"error": "storage_path does not match job"})
			return
		}

		if status == "PROCESSING" || status == "COMPLETED" || status == "FAILED" {
			writeJSON(response, http.StatusAccepted, map[string]string{"job_id": payload.JobID, "status": status})
			return
		}

		commandTag, err := pool.Exec(ctx, `UPDATE "Job" SET status = 'PROCESSING', "attemptCount" = "attemptCount" + 1, "updatedAt" = NOW() WHERE id = $1 AND status = 'PENDING'`, payload.JobID)
		if err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"error": "could not claim job"})
			return
		}
		if commandTag.RowsAffected() == 1 {
			if _, loaded := processing.LoadOrStore(payload.JobID, struct{}{}); !loaded {
				go func() {
					defer processing.Delete(payload.JobID)
					processCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Hour)
					defer cancel()
					if err := processCSV(processCtx, pool, payload.JobID, safePath); err != nil {
						if _, updateErr := pool.Exec(processCtx, `UPDATE "Job" SET status = 'FAILED', "errorMessage" = $2, "updatedAt" = NOW() WHERE id = $1`, payload.JobID, err.Error()); updateErr != nil {
							log.Printf("mark job %s failed: %v", payload.JobID, updateErr)
						}
						log.Printf("process job %s: %v", payload.JobID, err)
					}
				}()
			}
		}

		writeJSON(response, http.StatusAccepted, map[string]string{"job_id": payload.JobID, "status": "PROCESSING"})
	})

	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown internal server: %v", err)
		}
	}()

	log.Printf("file-processor HTTP listening on %s", address)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func validateStoragePath(storagePath, uploadsDir string) (string, error) {
	cleanUploadRoot, err := filepath.Abs(uploadsDir)
	if err != nil {
		return "", errors.New("invalid uploads directory")
	}
	cleanPath, err := filepath.Abs(storagePath)
	if err != nil {
		return "", errors.New("invalid storage path")
	}
	relative, err := filepath.Rel(cleanUploadRoot, cleanPath)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", errors.New("storage path is outside uploads directory")
	}
	return cleanPath, nil
}

func writeJSON(response http.ResponseWriter, status int, payload any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(payload)
}
