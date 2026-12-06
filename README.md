# FFHub File Store

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-green)
![Pipeline](https://ci.fdfz.top/api/badges/2/status.svg)

FFHub 生态中的文件存储与分发服务：按 SHA-512 内容寻址落盘、用 PostgreSQL 保存元数据、用 Redis 做缓存，并通过短时效 HMAC 令牌保护内部管理接口与 app-managed 文件读取。

## 目录结构

与 fdfz-student-id 保持一致：

```text
cmd/server
internal/
  api/
    dto/            # JSON 视图
    handler/<域>/   # HTTP 处理器
    httpx/          # Wrap/BindJSON/Respond/body limit
    middleware/     # HMAC、student-id JWT、body limit
    router/
  authz/            # 文件读取/所有权授权判定
  errs/
  model/
  platform/
    cfg/
    crypto/         # filestore HMAC token
    db/             # PostgreSQL/Redis/迁移
    fileutils/      # 内容寻址文件工具
    storage/        # 存储目录
  service/<域>/
  validation/
```

详细规范见 [docs/architecture.md](docs/architecture.md)。

## 文件生命周期

| | `managed = true` | `managed = false` |
|---|---|---|
| 创建方 | 内部 HMAC 接口 | 用户 / OAuth |
| 管理方 | 上游 app | 文件所有者 |
| 可见性 | 无（NULL） | `public` / `private` |
| 计入用户占用 | 否 | 是 |
| 获取方式 | 统一 `GET /api/v1/file/*slug` + HMAC | 统一 `GET /api/v1/file/*slug` + student-id JWT |

## 鉴权

- HMAC：`Authorization: Bearer <HMAC token>` 或 `?token=`；用于 managed 文件读写和内部接口。
- student-id JWT：`Authorization: Bearer <student-id JWT>`；用于 unmanaged 文件的用户/OAuth/管理端操作。
- `GET /api/v1/file/*slug` 只返回文件内容；`GET /api/v1/info/*slug` 返回文件信息。
- `PATCH/DELETE /api/v1/files/file/*slug` 按令牌类型分派：
  - HMAC upload → managed 文件；
  - user token + `files.update` → 任意文件（管理端）；
  - user/oauth token + `file.update` / `file.delete` → 自己的 unmanaged 文件。
- 非管理员 JWT 访问 `/api/v1/file/*slug`、`/api/v1/info/*slug` 只能读取 unmanaged 且对自己可见的文件（自己的文件，或 `files.read.allowed` 可见的 public 文件）；managed 文件一律 403。
- 没有匿名文件访问。
- `managed` 字段只出现在管理端/HMAC 视角；用户/OAuth 响应不包含 `managed`，也看不到 managed 文件。

## API 概览

### 公网 `/api/v1`

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/file/*slug` | 获取文件内容；信息请使用 `/info/*slug` |
| `GET` | `/info/*slug` | 获取文件信息；HMAC 或 student-id JWT |
| `POST` | `/files` | 上传 unmanaged 文件（multipart） |
| `GET` | `/files` | 列出自己的文件 |
| `GET` | `/files/storage` | 自己的占用统计 |
| `GET` | `/files/search/info` | 搜索元信息 |
| `POST` | `/files/search/query` | 搜索当前用户可见文件 |
| `PATCH` | `/files/file/*slug` | 按令牌分派：用户改自己的文件 / 管理员改任意文件 / HMAC 改 managed |
| `DELETE` | `/files/file/*slug` | 按令牌分派：用户删自己的文件 / 管理员删任意文件 / HMAC 删 managed |

### 内网 `/api/internal`

| 方法 | 路径 | 说明 |
|---|---|---|
| `POST` | `/upload/store` | managed 上传 |
| `POST` | `/ban/*slug` | 封禁 |
| `DELETE` | `/ban/*slug` | 解封 |
| `GET` | `/files` | 管理端按 slug 前缀列出（需 `files.list`） |

管理端列表只监听内网 `11411`，需要反向代理暴露给管理前端；管理员修改/删除走公网合并端点，由 `files.update` 鉴权。

## 权限

权限定义在 fdfz-student-id 的核心应用下：

| 权限 | OAuth 可申请 | 说明 |
|---|---|---|
| `student_id:filestore.file.read` | 是 | 读自己的文件 |
| `student_id:filestore.file.update` | 是 | 改自己的名称/描述/可见性 |
| `student_id:filestore.file.upload` | 是 | 上传 |
| `student_id:filestore.file.delete` | 是 | 删除自己的文件 |
| `student_id:filestore.files.read.allowed` | 否 | 第一方按可见性读他人 public |
| `student_id:filestore.files.read` | 否 | 管理端无视可见性读取 |
| `student_id:filestore.files.list` | 否 | 管理端列出全部 |
| `student_id:filestore.files.update` | 否 | 管理端修改/删除全部 |

`user` 角色默认拥有前五个；`admin` 角色通过 `student_id:**` 自动拥有全部。OAuth 应用只能在 `requested_perms` 中登记前四个 `file.*`，不能读取他人文件。

## 配置

复制 `.env.example` 并按需填写。新增配置：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `STUDENT_ID_API_BASE_URL` | `https://student-id.fdfz.top` | student-id API 根地址 |
| `STUDENT_ID_ISSUER` | `fdfz-student-id` | JWT issuer |
| `STUDENT_ID_JWKS_URL` | 由 API_BASE 派生 | JWKS 地址 |
| `STUDENT_ID_CLAIMS_URL` | 由 API_BASE 派生 | claims 地址 |
| `STUDENT_ID_TIMEOUT` | `10s` | 请求超时 |
| `STUDENT_ID_JWKS_TTL` | `10m` | JWKS 缓存 |
| `STUDENT_ID_CLAIMS_TTL` | `1m` | 权限缓存 |
| `USER_FILE_SLUG_PREFIX` | `/uploads` | 用户文件固定 slug 前缀 |

用户上传没有单文件大小上限；app-managed 上传仍由调用方/`max_bytes` 控制。

## 许可证

本项目基于 [MIT License](LICENSE) 开源，Copyright © 2026 FDFZers。
