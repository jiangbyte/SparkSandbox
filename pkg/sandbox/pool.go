package sandbox

// PoolStats 暴露池化/并发相关指标（当前以信号量闸门实现，workdir 按次回收）。
type PoolStats struct {
	Size          int
	MaxConcurrent int
	InFlight      int64
}

// Stats 返回池统计。
func (e *Engine) Stats() PoolStats {
	return PoolStats{
		Size:          e.cfg.PoolSize,
		MaxConcurrent: e.cfg.MaxConcurrent,
		InFlight:      e.inFlight.Load(),
	}
}
