package orphan

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/platform/fileutils"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/filemeta"
)

const (
	// OrphanBlobGracePeriod 是孤立 blob 的延迟删除宽限期。
	// 宽限期内同一内容再次上传时可以直接复用磁盘上的文件：既省去一次完整写入，
	// 也避免「一边删除一边复用」导致元数据指向已被删除的 blob。
	OrphanBlobGracePeriod = 5 * time.Minute

	// orphanBlobRetryInterval 是引用检查失败后重新检查的间隔。
	orphanBlobRetryInterval = time.Minute

	// orphanBlobCheckTimeout 限制单次引用检查的耗时。
	orphanBlobCheckTimeout = 5 * time.Second
)

// blobReferenceChecker 检查 blob 是否仍被文件元数据引用。
type blobReferenceChecker func(ctx context.Context, sha512 string) (bool, *errs.Error)

// orphanPlan 是一次延迟删除计划；timer 指向当前等待触发的定时器。
type orphanPlan struct {
	timer *time.Timer
}

// orphanRemover 维护孤立 blob 的延迟删除计划。
//
// 同一个 blob 最多只有一个计划，被取消后不再删除；真正删除前会重新检查引用，
// 因此期间 blob 被重新引用时不会误删。
type orphanRemover struct {
	grace time.Duration
	retry time.Duration
	check blobReferenceChecker
	path  func(sha512 string) string

	mu    sync.Mutex
	plans map[string]*orphanPlan
}

func newOrphanRemover(grace, retry time.Duration, check blobReferenceChecker) *orphanRemover {
	return &orphanRemover{
		grace: grace,
		retry: retry,
		check: check,
		path:  storage.FilePath,
		plans: make(map[string]*orphanPlan),
	}
}

// pendingOrphanBlobs 是进程内的延迟删除计划。
// 注意：计划只保存在内存中，进程重启会丢弃未到期的计划，
// 对应的 blob 会残留（只占用存储空间），必要时可人工清理。
var pendingOrphanBlobs = newOrphanRemover(
	OrphanBlobGracePeriod,
	orphanBlobRetryInterval,
	filemeta.CheckSHA512Exists,
)

// ScheduleOrphanBlobRemoval 安排删除不再被引用的 blob，实际删除推迟 OrphanBlobGracePeriod。
// 已有计划不会被重置，避免反复调度无限延后清理。
func ScheduleOrphanBlobRemoval(sha512 string) {
	if !fileutils.ValidSHA512(sha512) {
		return
	}
	pendingOrphanBlobs.schedule(sha512)
}

// CancelOrphanBlobRemoval 取消 blob 的延迟删除计划，表示即将重新引用它。
// 返回 true 表示 blob 仍在磁盘上，调用方可以直接复用而无需重新写入。
func CancelOrphanBlobRemoval(sha512 string) bool {
	if !fileutils.ValidSHA512(sha512) {
		return false
	}
	return pendingOrphanBlobs.cancel(sha512)
}

// ReusableBlob 取消 blob 的延迟删除计划（如果有），并返回其大小；
// ok 为 false 表示磁盘上没有该 blob，调用方需要重新上传。
func ReusableBlob(sha512 string) (size int64, ok bool, err error) {
	if !fileutils.ValidSHA512(sha512) {
		return 0, false, nil
	}
	return pendingOrphanBlobs.reuse(sha512)
}

// schedule 登记延迟删除计划；已有计划时保留原来的截止时间。
func (o *orphanRemover) schedule(sha512 string) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.plans[sha512]; ok {
		return
	}
	o.armLocked(sha512, o.grace)
}

// cancel 取消待执行的删除计划，并确认 blob 仍在磁盘上。
func (o *orphanRemover) cancel(sha512 string) bool {
	o.mu.Lock()
	plan, ok := o.plans[sha512]
	if ok {
		plan.timer.Stop()
		delete(o.plans, sha512)
	}
	o.mu.Unlock()

	if !ok {
		return false
	}

	// 删除只在持有 o.mu 时进行，计划取消后不会再有人删掉该文件，这里可以安全地检查。
	if _, err := os.Stat(o.path(sha512)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("Failed to stat blob", "error", err, "sha512", sha512)
		}
		return false
	}
	return true
}

// reuse 取消待执行的删除计划（如果有），并返回 blob 的大小。
func (o *orphanRemover) reuse(sha512 string) (int64, bool, error) {
	o.mu.Lock()
	if plan, ok := o.plans[sha512]; ok {
		plan.timer.Stop()
		delete(o.plans, sha512)
	}
	o.mu.Unlock()

	info, err := os.Stat(o.path(sha512))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return info.Size(), true, nil
}

// tryRemove 是计划的到期动作：重新检查引用后再删除，检查失败则稍后重试。
func (o *orphanRemover) tryRemove(sha512 string, plan *orphanPlan) {
	ctx, cancel := context.WithTimeout(context.Background(), orphanBlobCheckTimeout)
	referenced, checkErr := o.check(ctx, sha512)
	cancel()

	if checkErr != nil {
		slog.Warn("Failed to check blob reference", "error", checkErr.Info, "sha512", sha512)
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	// 检查期间计划可能已被取消或被新计划替换，只有当前计划才能执行这次删除。
	if current, ok := o.plans[sha512]; !ok || current != plan {
		return
	}

	if checkErr != nil {
		o.armLocked(sha512, o.retry)
		return
	}

	delete(o.plans, sha512)
	if referenced {
		return
	}

	// 在锁内删除：取消计划的调用方依赖这把锁，确认取消之后 blob 不会再被删除。
	if err := os.Remove(o.path(sha512)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("Failed to remove orphan blob", "error", err, "sha512", sha512)
	}
}

// armLocked 为 blob 登记一个新的计划并启动定时器；调用方必须持有 o.mu。
func (o *orphanRemover) armLocked(sha512 string, delay time.Duration) {
	plan := &orphanPlan{}
	o.plans[sha512] = plan
	plan.timer = time.AfterFunc(delay, func() { o.tryRemove(sha512, plan) })
}
