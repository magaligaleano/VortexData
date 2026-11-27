package main

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	workerCount = 8
	batchSize   = 500
)

type csvRow struct {
	rowNumber int
	fields    []string
}

type validationResult struct {
	rowNumber int
	data      []byte
	valid     bool
	err       error
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("create database pool: %v", err)
	}
	defer pool.Close()

	log.Println("file-processor ready")

	internalAddress := os.Getenv("PROCESSOR_HTTP_ADDRESS")
	if internalAddress == "" {
		internalAddress = ":8081"
	}
	internalToken := os.Getenv("INTERNAL_PROCESSOR_TOKEN")
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- startInternalServer(ctx, pool, internalAddress, internalToken, os.Getenv("UPLOADS_DIR"))
	}()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("file-processor shutting down")
			return
		case err := <-serverErrors:
			if err != nil {
				log.Fatalf("internal HTTP server: %v", err)
			}
			return
		case <-ticker.C:
			if err := processNextJob(ctx, pool); err != nil {
				log.Printf("process job: %v", err)
			}
		}
	}
}

func processNextJob(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `
		UPDATE "Job"
		SET status = 'PENDING', "errorMessage" = NULL, "updatedAt" = NOW()
		WHERE status = 'PROCESSING' AND "updatedAt" < NOW() - INTERVAL '30 minutes'
	`); err != nil {
		return fmt.Errorf("recover stale jobs: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin claim transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var id, storagePath string
	err = tx.QueryRow(ctx, `
		SELECT id, "storagePath"
		FROM "Job"
		WHERE status = 'PENDING'
		ORDER BY "createdAt"
		FOR UPDATE SKIP LOCKED
		LIMIT 1
	`).Scan(&id, &storagePath)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claim job: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE "Job" SET status = 'PROCESSING', "attemptCount" = "attemptCount" + 1, "updatedAt" = NOW() WHERE id = $1`, id); err != nil {
		return fmt.Errorf("mark job processing: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit job claim: %w", err)
	}

	if err := processCSV(ctx, pool, id, storagePath); err != nil {
		_, updateErr := pool.Exec(ctx, `UPDATE "Job" SET status = 'FAILED', "errorMessage" = $2, "updatedAt" = NOW() WHERE id = $1`, id, err.Error())
		if updateErr != nil {
			return fmt.Errorf("process job: %v; mark failed: %w", err, updateErr)
		}
		return err
	}
	return nil
}

func processCSV(ctx context.Context, pool *pgxpool.Pool, jobID, storagePath string) (resultErr error) {
	jobCtx, stopHeartbeat := startJobHeartbeat(ctx, pool, jobID)
	defer func() {
		if err := stopHeartbeat(); err != nil {
			if resultErr == nil {
				resultErr = err
			} else {
				resultErr = fmt.Errorf("%v; %w", resultErr, err)
			}
		}
	}()
	defer func() {
		if err := os.Remove(storagePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			if resultErr == nil {
				resultErr = fmt.Errorf("remove CSV: %w", err)
			} else {
				resultErr = fmt.Errorf("%v; remove CSV: %w", resultErr, err)
			}
		}
	}()

	if _, err := pool.Exec(ctx, `DELETE FROM "ProcessedRecord" WHERE "jobId" = $1`, jobID); err != nil {
		return fmt.Errorf("prepare idempotent processing: %w", err)
	}
	defer func() {
		if resultErr == nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanupCtx, `DELETE FROM "ProcessedRecord" WHERE "jobId" = $1`, jobID); err != nil {
			log.Printf("clean partial records for job %s: %v", jobID, err)
		}
	}()

	file, err := os.Open(storagePath)
	if err != nil {
		return fmt.Errorf("open CSV: %w", err)
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	headers, err := reader.Read()
	if err == io.EOF {
		return fmt.Errorf("CSV has no header row")
	}
	if err != nil {
		return fmt.Errorf("read CSV header: %w", err)
	}
	if err := validateHeaders(headers); err != nil {
		return err
	}

	rows := make(chan csvRow, batchSize)
	results := make(chan validationResult, batchSize)
	var workers sync.WaitGroup

	for i := 0; i < workerCount; i++ {
		workers.Add(1)
		go validateRows(jobCtx, headers, rows, results, &workers)
	}

	go func() {
		defer close(rows)
		rowNumber := 1
		for {
			fields, readErr := reader.Read()
			if readErr == io.EOF {
				return
			}
			rowNumber++
			if readErr != nil {
				results <- validationResult{rowNumber: rowNumber, err: fmt.Errorf("read CSV row: %w", readErr)}
				return
			}
			select {
			case rows <- csvRow{rowNumber: rowNumber, fields: append([]string(nil), fields...)}:
			case <-jobCtx.Done():
				return
			}
		}
	}()

	go func() {
		workers.Wait()
		close(results)
	}()

	totalRows, validRows, invalidRows := 0, 0, 0
	batch := make([]validationResult, 0, batchSize)
	var processingErr error

	for result := range results {
		if result.err != nil && processingErr == nil {
			processingErr = result.err
		}
		if result.err != nil {
			continue
		}
		totalRows++
		if !result.valid {
			invalidRows++
			continue
		}
		validRows++
		batch = append(batch, result)
		if len(batch) == batchSize {
			if err := insertBatch(jobCtx, pool, jobID, batch); err != nil && processingErr == nil {
				processingErr = err
			}
			batch = batch[:0]
		}
	}

	if len(batch) > 0 && processingErr == nil {
		processingErr = insertBatch(jobCtx, pool, jobID, batch)
	}
	if processingErr != nil {
		return processingErr
	}
	if err := stopHeartbeat(); err != nil {
		return err
	}

	_, err = pool.Exec(ctx, `
		UPDATE "Job"
		SET status = 'COMPLETED', "totalRows" = $2, "validRows" = $3, "invalidRows" = $4, "updatedAt" = NOW()
		WHERE id = $1
	`, jobID, totalRows, validRows, invalidRows)
	if err != nil {
		return fmt.Errorf("complete job: %w", err)
	}
	return nil
}

func startJobHeartbeat(ctx context.Context, pool *pgxpool.Pool, jobID string) (context.Context, func() error) {
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	var heartbeatErr error
	var stopOnce sync.Once

	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-jobCtx.Done():
				done <- nil
				return
			case <-ticker.C:
				commandTag, err := pool.Exec(jobCtx, `UPDATE "Job" SET "updatedAt" = NOW() WHERE id = $1 AND status = 'PROCESSING'`, jobID)
				if err != nil {
					done <- fmt.Errorf("heartbeat job %s: %w", jobID, err)
					cancel()
					return
				}
				if commandTag.RowsAffected() != 1 {
					done <- fmt.Errorf("heartbeat job %s: job is no longer processing", jobID)
					cancel()
					return
				}
			}
		}
	}()

	return jobCtx, func() error {
		stopOnce.Do(func() {
			cancel()
			heartbeatErr = <-done
		})
		return heartbeatErr
	}
}

func validateRows(ctx context.Context, headers []string, rows <-chan csvRow, results chan<- validationResult, workers *sync.WaitGroup) {
	defer workers.Done()
	for row := range rows {
		if len(row.fields) != len(headers) {
			results <- validationResult{rowNumber: row.rowNumber}
			continue
		}

		data := make(map[string]string, len(headers))
		valid := true
		for i, header := range headers {
			if header == "" || row.fields[i] == "" {
				valid = false
				break
			}
			data[header] = row.fields[i]
		}
		if !valid {
			results <- validationResult{rowNumber: row.rowNumber}
			continue
		}

		encoded, err := json.Marshal(data)
		results <- validationResult{rowNumber: row.rowNumber, data: encoded, valid: err == nil, err: err}
	}
}

func insertBatch(ctx context.Context, pool *pgxpool.Pool, jobID string, rows []validationResult) error {
	_, err := pool.CopyFrom(ctx, pgx.Identifier{"ProcessedRecord"}, []string{"id", "jobId", "rowNumber", "data"}, pgx.CopyFromSlice(len(rows), func(index int) ([]any, error) {
		id, err := newUUID()
		if err != nil {
			return nil, err
		}
		return []any{id, jobID, rows[index].rowNumber, string(rows[index].data)}, nil
	}))
	if err != nil {
		return fmt.Errorf("insert batch: %w", err)
	}
	return nil
}

func validateHeaders(headers []string) error {
	if len(headers) == 0 {
		return fmt.Errorf("CSV header row is empty")
	}
	seen := make(map[string]struct{}, len(headers))
	for _, header := range headers {
		if header == "" {
			return fmt.Errorf("CSV contains an empty header")
		}
		if _, exists := seen[header]; exists {
			return fmt.Errorf("CSV contains duplicate header %q", header)
		}
		seen[header] = struct{}{}
	}
	return nil
}

func newUUID() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(bytes[0:4]),
		hex.EncodeToString(bytes[4:6]),
		hex.EncodeToString(bytes[6:8]),
		hex.EncodeToString(bytes[8:10]),
		hex.EncodeToString(bytes[10:16])), nil
}
