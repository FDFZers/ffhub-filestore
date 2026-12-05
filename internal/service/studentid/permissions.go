package studentid

// student-id 中 filestore 的权限串。
// 单数 file.* 表示自己的文件；复数 files.* 表示他人/全局文件；allowed 表示按可见性放行。
const (
	PermissionFileRead   = "student_id:filestore.file.read"
	PermissionFileUpdate = "student_id:filestore.file.update"
	PermissionFileUpload = "student_id:filestore.file.upload"
	PermissionFileDelete = "student_id:filestore.file.delete"

	PermissionFilesReadAllowed = "student_id:filestore.files.read.allowed"
	PermissionFilesRead        = "student_id:filestore.files.read"
	PermissionFilesList        = "student_id:filestore.files.list"
	PermissionFilesUpdate      = "student_id:filestore.files.update"
)

// TokenTypeUser 与 TokenTypeOAuth 对应 student-id JWT 中的 token_type。
const (
	TokenTypeUser  = "user"
	TokenTypeOAuth = "oauth"
)
