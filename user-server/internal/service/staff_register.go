package service

import (
	"os"
	"strings"
)

// staffRegisterNeedsApproval 员工自助注册是否落「待审核」态（默认关闭，保持上游行为）。
//
// 开启（STAFF_REGISTER_APPROVAL=1/true/on/yes）后，POST /api/auth/register 创建的
// SystemUser 为 Status=0 / Enabled=false / Role=staff，且**不签发令牌**：
//   - 登录侧既有校验（internal/service/auth.go: `user.Status != 1 || !user.Enabled`
//     → 「用户已被禁用」）天然拦住未审核账号，无需改登录链路；
//   - 管理员在「系统管理 → 团队与权限 → 人员管理」编辑该用户、置为「启用」并选择
//     角色即完成审核（复用既有 PUT /api/system/users/:id，不新增审批接口）。
//
// 关闭时行为与上游完全一致（注册即用，Role=user）。开关只影响注册落库形态，
// 不影响登录/令牌/租户隔离等其他语义。
func staffRegisterNeedsApproval() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("STAFF_REGISTER_APPROVAL"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
