# FFHub File Store

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-green)
![Pipeline](https://ci.fdfz.top/api/badges/2/status.svg)

FFHub 生态中的文件存储与分发服务：按 SHA-512 内容寻址落盘、用 PostgreSQL 保存元数据、用 Redis 做缓存，并通过短时效 HMAC 令牌保护文件读取与内部管理接口。

## 许可证

本项目基于 [MIT License](LICENSE) 开源，Copyright © 2026 FDFZers。
