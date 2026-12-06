// Package authz 集中实现文件读取与所有权的授权判定。
package authz

import (
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/studentid"
)

// IsAdmin 判断上下文是否是管理端 user token。
// 只有 user token + files.read 才视为管理员；OAuth 令牌无法获得 files.read。
func IsAdmin(ctx *studentid.UserContext) bool {
	return ctx != nil &&
		ctx.TokenType == studentid.TokenTypeUser &&
		ctx.HasPermission(studentid.PermissionFilesRead)
}

// AuthorizeFileRead 判断 JWT 调用方是否能读取文件；full 表示管理端完整视图。
// 非管理员只能读取 unmanaged 且对自己可见的文件。
func AuthorizeFileRead(ctx *studentid.UserContext, meta *model.FileMetadata) (full bool, err *errs.Error) {
	if ctx == nil {
		return false, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}

	if IsAdmin(ctx) {
		return true, nil
	}

	// 非管理员一律不能通过用户接口读取 managed 文件。
	if meta.Managed {
		return false, errs.ForbiddenError().AppendDetails("受管理的文件不支持用户接口访问").Seal()
	}

	if meta.UserID.Valid && meta.UserID.Int64 == ctx.UserID && ctx.HasPermission(studentid.PermissionFileRead) {
		return false, nil
	}

	if meta.Visibility == model.FileVisibilityPublic && ctx.HasPermission(studentid.PermissionFilesReadAllowed) {
		return false, nil
	}

	if meta.UserID.Valid && meta.UserID.Int64 == ctx.UserID {
		return false, errs.PermissionDeniedError().AppendDetails("权限不足").Seal()
	}

	return false, errs.NotFoundError().AppendDetails("文件不存在").Seal()
}

// AuthorizeFileOwner 判断 JWT 调用方是否是文件所有者，且文件未被 app 管理。
func AuthorizeFileOwner(ctx *studentid.UserContext, meta *model.FileMetadata) *errs.Error {
	if ctx == nil {
		return errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}
	if meta.Managed {
		return errs.ForbiddenError().AppendDetails("受管理的文件不支持用户接口操作").Seal()
	}
	if !meta.UserID.Valid || meta.UserID.Int64 != ctx.UserID {
		return errs.NotFoundError().AppendDetails("文件不存在").Seal()
	}
	return nil
}
