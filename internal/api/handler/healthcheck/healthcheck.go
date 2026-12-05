package healthcheck

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/platform/db"
)

type HealthStatus struct {
	Status    string           `json:"status"` // "UP", "DOWN", "DEGRADED"
	Timestamp string           `json:"timestamp"`
	Checks    map[string]Check `json:"checks,omitempty"`
}

type Check struct {
	Status   string `json:"status"` // "UP" or "DOWN"
	Message  string `json:"message,omitempty"`
	Duration string `json:"duration,omitempty"`
}

var timeout = time.Second * 10

func check(ctx context.Context) HealthStatus {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	result := HealthStatus{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Checks:    make(map[string]Check),
	}

	var mu sync.Mutex
	var wg sync.WaitGroup

	allUp := true

	repo := db.R

	// PostgreSQL
	wg.Go(func() {
		start := time.Now()
		check := Check{}

		if repo == nil || repo.PDB == nil {
			check = Check{Status: "DOWN", Message: "postgres connection is nil"}
		} else {
			err := repo.PDB.Ping(ctx)
			dur := time.Since(start)
			check.Duration = dur.String()
			if err != nil {
				check.Status = "DOWN"
				check.Message = err.Error()
			} else {
				check.Status = "UP"
			}
		}

		mu.Lock()
		result.Checks["postgres"] = check
		if check.Status != "UP" {
			allUp = false
		}
		mu.Unlock()
	})

	// Redis
	wg.Go(func() {
		start := time.Now()
		check := Check{}

		if repo == nil || repo.RDB == nil {
			check = Check{Status: "DOWN", Message: "redis client is nil"}
		} else {
			err := repo.RDB.Ping(ctx).Err()
			dur := time.Since(start)
			check.Duration = dur.String()
			if err != nil {
				check.Status = "DOWN"
				check.Message = err.Error()
			} else {
				check.Status = "UP"
			}
		}

		mu.Lock()
		result.Checks["redis"] = check
		if check.Status != "UP" {
			allUp = false
		}
		mu.Unlock()
	})

	wg.Wait()

	if allUp {
		result.Status = "UP"
	} else {
		result.Status = "DOWN"
	}

	return result
}

func RegisterHealthCheckRoutes(r *gin.Engine) {
	r.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{})
	})

	r.GET("/healthz", func(c *gin.Context) {
		status := check(c.Request.Context())

		code := http.StatusOK
		if status.Status != "UP" {
			code = http.StatusServiceUnavailable
		}

		c.JSON(code, status)
	})
}
