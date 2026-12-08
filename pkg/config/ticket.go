package config

// TicketConfig 工单模块配置（批次 X4：附件本地存储 v1）。
type TicketConfig struct {
	// AttachmentDir 附件存储根目录。默认空=功能关闭（诚实降级：
	// 上传/下载端点 503）；配置后启动时确保目录存在。
	// 诚实边界：单实例本地存储——多实例部署各持副本不一致、
	// 容器重建文件即失，生产对象存储为后续切片（ops/ticket-contract.md §8）。
	AttachmentDir string `mapstructure:"attachment_dir"`
	// AttachmentMaxBytes 单附件大小上限，默认 10MB。
	AttachmentMaxBytes int64 `mapstructure:"attachment_max_bytes"`
}
