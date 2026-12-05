// Package authz 集中实现文件读取与所有权的授权判定。
package authz

import (
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/studentid"
)

// AuthorizeFileRead 判断 JWT 调用方是否能读取文件；full 表示管理端完整视图。
func AuthorizeFileRead(ctx *studentid.UserContext, meta *model.FileMetadata) (full bool, err *errs.Error) {
	if ctx == nil {
		return false, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}

	// 管理端无可见性限制；OAuth 令牌拿不到 files.read，因此不会走到这里。
	if ctx.TokenType == studentid.TokenTypeUser && ctx.HasPermission(studentid.PermissionFilesRead) {
		return true, nil
	}

	if meta.Managed {
		return false, errs.ForbiddenError().AppendDetails("受管理的文件不支持用户接口访问").Seal()
	}

	if meta.UserID.Valid && meta.UserID.Int64 == ctx.UserID {
		if ctx.HasPermission(studentid.PermissionFileRead) {
			return false, nil
		}
		return false, errs.PermissionDeniedError().AppendDetails("权限不足").Seal()
	}

	if meta.Visibility == model.FileVisibilityPublic && ctx.HasPermission(studentid.PermissionFilesReadAllowed) {
		return false, nil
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
