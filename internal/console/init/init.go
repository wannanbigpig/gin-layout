package init

import (
	"fmt"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	consolex "github.com/wannanbigpig/gin-layout/internal/console"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/service/system"
)

const (
	// 路由初始化命令完成时的提示。
	msgProcessingComplete = "Processing complete."
	// 初始化路由元数据失败时的提示。
	msgFailedToSaveRoute = "Failed to save the initial route data to the routing table."
	// 用户接口权限重建完成时的提示。
	msgUserPermissionComplete = "User API permissions rebuilt successfully."
	// 用户接口权限重建失败时的提示。
	msgFailedToRebuildPerms = "Failed to rebuild final user API permissions."
)

var (
	// apiRouteAssumeYes 表示已通过 --yes 确认将路由声明同步到 API 表。
	apiRouteAssumeYes bool
	// rebuildPermissionsAssumeYes 表示已通过 --yes 确认重新计算用户的最终 API 权限。
	rebuildPermissionsAssumeYes bool

	// ApiRouteCmd 将声明的 API 路由和相关默认权限同步到数据库。
	ApiRouteCmd = &cobra.Command{
		Use:   "api-route",
		Short: "Initialize API route table",
		Long:  "This command synchronizes declared API routes and their default permissions for permission management and API documentation.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInitApiRoute()
		},
	}

	// RebuildUserPermissionsCmd 按数据库中的授权关系重建用户的最终 API 权限。
	RebuildUserPermissionsCmd = &cobra.Command{
		Use:   "rebuild-user-permissions",
		Short: "Rebuild final user API permissions from database relationships",
		Long:  "This command rebuilds final user API permissions from database user, department, role, menu, and API relationships.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRebuildUserPermissions()
		},
	}
)

// init 为路由同步和用户权限重建命令注册确认选项。
func init() {
	ApiRouteCmd.Flags().BoolVarP(&apiRouteAssumeYes, "yes", "y", false, "Skip confirmation prompt")
	RebuildUserPermissionsCmd.Flags().BoolVarP(&rebuildPermissionsAssumeYes, "yes", "y", false, "Skip confirmation prompt")
}

// runInitApiRoute 执行API路由表初始化
func runInitApiRoute() error {
	// 用户确认
	if !consolex.ConfirmOperation("Synchronize API routes and default permissions to the database? [Y/N]: ", apiRouteAssumeYes) {
		fmt.Println("Operation cancelled.")
		return nil
	}

	// 调用服务层方法
	if err := system.InitApiRoutes(); err != nil {
		log.Logger.Error(msgFailedToSaveRoute, zap.Error(err))
		fmt.Println(msgFailedToSaveRoute)
		return err
	}

	fmt.Println(msgProcessingComplete)
	return nil
}

// runRebuildUserPermissions 执行用户最终 API 权限重建。
func runRebuildUserPermissions() error {
	// 用户确认
	if !consolex.ConfirmOperation("This command rebuilds final user API permissions from database relationships. Are you sure to perform the operation? [Y/N]: ", rebuildPermissionsAssumeYes) {
		fmt.Println("Operation cancelled.")
		return nil
	}

	// 调用服务层方法
	if err := system.RebuildUserPermissions(); err != nil {
		log.Logger.Error(msgFailedToRebuildPerms, zap.Error(err))
		fmt.Println(msgFailedToRebuildPerms)
		return err
	}

	fmt.Println(msgUserPermissionComplete)
	return nil
}
