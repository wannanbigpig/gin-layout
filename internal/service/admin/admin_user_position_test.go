package admin

import (
	"testing"

	"github.com/stretchr/testify/require"

	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
)

func TestAssignmentRequiresBothDepartmentGrants(t *testing.T) {
	scope := assignmentScope{assign: departmentGrant{ids: []uint{1, 2}}, delegate: departmentGrant{ids: []uint{2, 3}}}
	require.False(t, scope.canGrantInDepartment(1))
	require.True(t, scope.canGrantInDepartment(2))
	require.False(t, scope.canGrantInDepartment(3))
	for _, tc := range []struct {
		name      string
		positions []resources.PositionOption
		deptID    uint
		wantCode  int
	}{
		{"plain in assignment scope", []resources.PositionOption{{ID: 5, Status: 1}}, 1, 0},
		{"grants belong to different departments", []resources.PositionOption{{ID: 5, Status: 1, HasRoles: true}}, 1, e.AuthorizationErr},
		{"both grants", []resources.PositionOption{{ID: 5, Status: 1, HasRoles: true}}, 2, 0},
		{"disabled even for role manager", []resources.PositionOption{{ID: 5, Status: 0}}, 2, e.PositionDisabled},
		{"missing", nil, 2, e.PositionNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAddedPositions([]uint{5}, tc.positions, scope.canGrantInDepartment(tc.deptID))
			if tc.wantCode == 0 {
				require.NoError(t, err)
				return
			}
			var be *e.BusinessError
			require.ErrorAs(t, err, &be)
			require.Equal(t, tc.wantCode, be.GetCode())
		})
	}
}

func TestPositionDrawerReportsWriteGrantsIndependentlyFromRead(t *testing.T) {
	for _, tc := range []struct {
		name             string
		scope            assignmentScope
		dept             uint
		assign, delegate bool
	}{
		{"read only", assignmentScope{read: departmentGrant{all: true}}, 2, false, false},
		{"read and role management without assignment", assignmentScope{read: departmentGrant{all: true}, delegate: departmentGrant{all: true}}, 2, false, false},
		{"role grant in another department", assignmentScope{read: departmentGrant{all: true}, assign: departmentGrant{ids: []uint{1}}, delegate: departmentGrant{ids: []uint{2}}}, 1, true, false},
		{"both write grants in one department", assignmentScope{read: departmentGrant{all: true}, assign: departmentGrant{ids: []uint{1, 2}}, delegate: departmentGrant{ids: []uint{2}}}, 2, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, tc.scope.read.contains(tc.dept))
			row := resources.DepartmentPositions{DeptID: tc.dept}
			tc.scope.setDepartmentCapabilities(&row)
			require.Equal(t, tc.assign, row.CanAssignPositions)
			require.Equal(t, tc.delegate, row.CanAssignRolePositions)
		})
	}
}
