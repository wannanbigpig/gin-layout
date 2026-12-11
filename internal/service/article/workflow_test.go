package article

import (
	"context"
	"slices"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

func TestIndependentReviewChecksBothWriterAndSubmitter(t *testing.T) {
	state := articleState{Status: model.ArticleStatusPending, EditedBy: 5, SubmittedBy: 9}
	for _, action := range []model.ArticleAction{model.ArticleActionApprove, model.ArticleActionReject} {
		if !state.ready(action) || !state.eligible(action, 7) {
			t.Fatalf("independent reviewer cannot %d", action)
		}
		for _, restricted := range []uint{5, 9} {
			if state.eligible(action, restricted) {
				t.Errorf("user %d can %d their own revision", restricted, action)
			}
		}
	}
}

func TestUnpublishingExistingReleaseDoesNotDependOnDraftStage(t *testing.T) {
	for _, status := range []uint8{model.ArticleStatusDraft, model.ArticleStatusPending, model.ArticleStatusApproved, model.ArticleStatusRejected, model.ArticleStatusPublished} {
		state := articleState{Status: status, PublishedRevisionID: 8}
		if !state.ready(model.ArticleActionUnpublish) {
			t.Errorf("cannot withdraw public release while work is %d", status)
		}
		state.PublishedRevisionID = 0
		if state.ready(model.ArticleActionUnpublish) {
			t.Errorf("can withdraw missing release while work is %d", status)
		}
	}
}

func TestSeparatePublicAndDepartmentPublishing(t *testing.T) {
	for _, visibility := range []uint8{model.ArticleVisibilityPublic, model.ArticleVisibilityDepartment, model.ArticleVisibilitySelected} {
		state := articleState{Status: model.ArticleStatusApproved, Visibility: visibility}
		if state.eligible(model.ArticleActionPublishPublic, 1) != (visibility == model.ArticleVisibilityPublic) ||
			state.eligible(model.ArticleActionPublish, 1) != (visibility != model.ArticleVisibilityPublic) {
			t.Errorf("incorrect publishing operation for %d", visibility)
		}
	}
}

func TestImmediatePublicationUsesItsOwnGrantAndCurrentRevision(t *testing.T) {
	actor := access.DataScopeInput{UID: 5, IsSuperAdmin: true}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(context.Background(), actor)
	if err != nil {
		t.Fatal(err)
	}
	rows := scopes.Rows(context.Background())
	for _, tc := range []struct {
		name   string
		status uint8
		grants []model.ArticleAction
		want   []model.ArticleAction
	}{
		{"draft with publish grant", model.ArticleStatusDraft, []model.ArticleAction{model.ArticleActionPublishImmediately}, []model.ArticleAction{model.ArticleActionPublishImmediately}},
		{"pending with publish grant", model.ArticleStatusPending, []model.ArticleAction{model.ArticleActionPublishImmediately}, []model.ArticleAction{model.ArticleActionPublishImmediately}},
		{"draft with both grants", model.ArticleStatusDraft, []model.ArticleAction{model.ArticleActionSubmit, model.ArticleActionPublishImmediately}, []model.ArticleAction{model.ArticleActionSubmit, model.ArticleActionPublishImmediately}},
		{"draft with only submit grant", model.ArticleStatusDraft, []model.ArticleAction{model.ArticleActionSubmit}, []model.ArticleAction{model.ArticleActionSubmit}},
		{"historically approved", model.ArticleStatusApproved, []model.ArticleAction{model.ArticleActionPublishImmediately, model.ArticleActionPublishPublic}, []model.ArticleAction{model.ArticleActionPublishPublic}},
		{"published", model.ArticleStatusPublished, []model.ArticleAction{model.ArticleActionPublishImmediately}, nil},
		{"rejected", model.ArticleStatusRejected, []model.ArticleAction{model.ArticleActionPublishImmediately}, nil},
		{"offline", model.ArticleStatusOffline, []model.ArticleAction{model.ArticleActionPublishImmediately}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := manageRow{
				ArticleListItem: resources.ArticleListItem{DeptID: 3, CreatedBy: actor.UID, Status: tc.status, Visibility: model.ArticleVisibilityPublic, CurrentRevisionID: 23},
				RevisionID:      23,
				EditedBy:        actor.UID,
				SubmittedBy:     actor.UID,
			}
			grants := make(map[model.ArticleAction]access.RecordRows)
			for _, action := range tc.grants {
				grants[action] = rows
			}
			row.setActions(grants, actor.UID)
			if !slices.Equal(row.AllowedActions, tc.want) {
				t.Fatalf("allowed actions=%v, want %v", row.AllowedActions, tc.want)
			}
			row.RevisionID = 22
			row.setActions(grants, actor.UID)
			if len(row.AllowedActions) != 0 {
				t.Fatalf("history should not have publication actions: %v", row.AllowedActions)
			}
		})
	}
}
