package admin_test

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/response"
)

func TestArticleTagConcurrentFirstCreation(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	tag, title := articleTagLockFixture(t, db)
	require.NoError(t, db.Unscoped().Delete(&tag).Error)
	writer := db.Begin()
	require.NoError(t, writer.Error)
	t.Cleanup(func() { _ = writer.Rollback().Error })
	pending := model.Tag{Name: tag.Name, BusinessType: tag.BusinessType, Status: 1}
	require.NoError(t, writer.Create(&pending).Error)
	fields := map[string]any{"dept_id": 1, "title": title, "content": "草稿", "tag_names": []string{tag.Name}}
	body := mustJSONBody(t, fields)

	candidateRead, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() {
		close(candidateRead)
		select {
		case <-release:
		case <-t.Context().Done():
		}
	})
	const hook = "test:tag_before_first_commit"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "tag" && tx.Error == nil {
			pause()
		}
	}))
	var requests sync.WaitGroup
	defer func() {
		resume()
		_ = writer.Rollback().Error
		requests.Wait()
		require.NoError(t, db.Callback().Query().Remove(hook))
	}()
	saved := make(chan *httptest.ResponseRecorder, 1)
	requests.Go(func() { saved <- postRequest("/admin/v1/article/create", &body) })
	awaitFileQuery(t, candidateRead)
	require.NoError(t, writer.Commit().Error)
	resume()
	requireArticleTagRevision(t, db, awaitArticleTagResult(t, saved), model.ArticleTaxon{ID: pending.ID, Name: tag.Name})
}

func TestArticleTagDeleteAndReuseUsePrimaryOrder(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, deleteFirst := range []bool{true, false} {
		label := "reuse_first"
		if deleteFirst {
			label = "delete_first"
		}
		t.Run(label, func(t *testing.T) {
			tag, title := articleTagLockFixture(t, db)
			fields := map[string]any{"dept_id": 1, "title": title, "content": "草稿", "tag_names": []string{tag.Name}}
			firstLocked, secondStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			pause := sync.OnceFunc(func() {
				close(firstLocked)
				select {
				case <-release:
				case <-t.Context().Done():
				}
			})
			started := sync.OnceFunc(func() { close(secondStarted) })
			const before, after = "test:tag_primary_before", "test:tag_primary_after"
			firstStrength, secondStrength := "SHARE", "UPDATE"
			if deleteFirst {
				firstStrength, secondStrength = secondStrength, firstStrength
			}
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(before, func(tx *gorm.DB) {
				lock, locked := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "tag" && locked && lock.Strength == secondStrength {
					started()
				}
			}))
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(after, func(tx *gorm.DB) {
				lock, locked := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "tag" && locked && lock.Strength == firstStrength && tx.Error == nil {
					pause()
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				resume()
				requests.Wait()
				require.NoError(t, db.Callback().Query().Remove(before))
				require.NoError(t, db.Callback().Query().Remove(after))
			}()

			deleted, saved := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			deleteBody := mustJSONBody(t, map[string]uint{"id": tag.ID})
			saveBody := mustJSONBody(t, fields)
			remove := func() { deleted <- postRequest("/admin/v1/tag/delete", &deleteBody) }
			save := func() { saved <- postRequest("/admin/v1/article/create", &saveBody) }
			if deleteFirst {
				requests.Go(remove)
				awaitFileQuery(t, firstLocked)
				requests.Go(save)
			} else {
				requests.Go(save)
				awaitFileQuery(t, firstLocked)
				requests.Go(remove)
			}
			awaitFileQuery(t, secondStarted)
			select {
			case rec := <-saved:
				t.Fatalf("文章提前返回：%s", rec.Body.String())
			case rec := <-deleted:
				t.Fatalf("删除提前返回：%s", rec.Body.String())
			case <-time.After(60 * time.Millisecond):
			}
			resume()
			savedResult := awaitArticleTagResult(t, saved)
			deleteResult := awaitArticleTagResult(t, deleted)
			wantID := tag.ID
			if deleteFirst {
				require.Equal(t, e.SUCCESS, deleteResult.Code, deleteResult.Msg)
				require.ErrorIs(t, db.First(&model.Tag{}, tag.ID).Error, gorm.ErrRecordNotFound)
				var rebuilt model.Tag
				require.NoError(t, db.Where("business_type = ? AND name = ?", tag.BusinessType, tag.Name).Take(&rebuilt).Error)
				require.NotEqual(t, tag.ID, rebuilt.ID)
				wantID = rebuilt.ID
			} else {
				require.Equal(t, e.InvalidParameter, deleteResult.Code, deleteResult.Msg)
				require.Equal(t, "文章版本仍在使用此项，可将其停用", deleteResult.Msg)
			}
			requireArticleTagRevision(t, db, savedResult, model.ArticleTaxon{ID: wantID, Name: tag.Name})
		})
	}
}

func TestArticleMixedTagsAndRenameUsePrimaryOrder(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, first := range []string{"rename", "article"} {
		t.Run(first, func(t *testing.T) {
			tag, title := articleTagLockFixture(t, db)
			name := uniqueCompactTestName("new_tag_lock")
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("business_type = ? AND name = ?", tag.BusinessType, name).Delete(&model.Tag{}).Error)
			})
			firstLocked, secondStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			pause := sync.OnceFunc(func() {
				close(firstLocked)
				<-release
			})
			started := sync.OnceFunc(func() { close(secondStarted) })
			firstStrength, secondStrength := "UPDATE", "SHARE"
			if first == "article" {
				firstStrength, secondStrength = secondStrength, firstStrength
			}
			const before, after = "test:mixed_tag_lock_before", "test:mixed_tag_lock_after"
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(before, func(tx *gorm.DB) {
				lock, _ := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "tag" && lock.Strength == secondStrength {
					started()
				}
			}))
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(after, func(tx *gorm.DB) {
				lock, _ := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "tag" && lock.Strength == firstStrength && tx.Error == nil {
					pause()
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				resume()
				requests.Wait()
				require.NoError(t, db.Callback().Query().Remove(before))
				require.NoError(t, db.Callback().Query().Remove(after))
			}()

			renamed, saved := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
			renameBody := mustJSONBody(t, map[string]any{"id": tag.ID, "name": name})
			saveBody := mustJSONBody(t, map[string]any{
				"dept_id": 1, "title": title, "content": "草稿", "tag_ids": []uint{tag.ID}, "tag_names": []string{name},
			})
			rename := func() { renamed <- postRequest("/admin/v1/article-tag/update", &renameBody) }
			save := func() { saved <- postRequest("/admin/v1/article/create", &saveBody) }
			if first == "rename" {
				requests.Go(rename)
				awaitFileQuery(t, firstLocked)
				requests.Go(save)
			} else {
				requests.Go(save)
				awaitFileQuery(t, firstLocked)
				requests.Go(rename)
			}
			awaitFileQuery(t, secondStarted)
			select {
			case rec := <-renamed:
				t.Fatalf("改名提前返回：%s", rec.Body.String())
			case rec := <-saved:
				t.Fatalf("文章提前返回：%s", rec.Body.String())
			case <-time.After(60 * time.Millisecond):
			}
			resume()
			renameResult, saveResult := awaitArticleTagResult(t, renamed), awaitArticleTagResult(t, saved)
			if first == "rename" {
				require.Equal(t, e.SUCCESS, renameResult.Code, renameResult.Msg)
				requireArticleTagRevision(t, db, saveResult, model.ArticleTaxon{ID: tag.ID, Name: name})
				return
			}
			require.Equal(t, e.InvalidParameter, renameResult.Code, renameResult.Msg)
			require.Equal(t, "当前目录中已有同名记录", renameResult.Msg)
			var created model.Tag
			require.NoError(t, db.Where("business_type = ? AND name = ?", tag.BusinessType, name).Take(&created).Error)
			require.NotEqual(t, tag.ID, created.ID)
			requireArticleTagRevision(t, db, saveResult,
				model.ArticleTaxon{ID: tag.ID, Name: tag.Name}, model.ArticleTaxon{ID: created.ID, Name: name})
		})
	}
}

func TestArticleTagReuseWithOldSnapshot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, replacementStatus := range []uint8{1, 0} {
		label := "rebuilt"
		if replacementStatus == 0 {
			label = "rebuilt_disabled"
		}
		t.Run(label, func(t *testing.T) {
			tag, title := articleTagLockFixture(t, db)
			fields := map[string]any{"dept_id": 1, "title": title, "content": "草稿"}
			body := mustJSONBody(t, fields)
			saved := decodeResult(t, postRequest("/admin/v1/article/create", &body))
			require.Equal(t, e.SUCCESS, saved.Code, saved.Msg)
			info := saved.Data.(map[string]any)
			fields["id"], fields["version"], fields["tag_names"] = info["id"], info["version"], []string{tag.Name}
			updateBody := mustJSONBody(t, fields)

			oldSnapshot, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			pause := sync.OnceFunc(func() {
				close(oldSnapshot)
				select {
				case <-release:
				case <-t.Context().Done():
				}
			})
			const hook = "test:tag_old_article_snapshot"
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
				if _, loadingRevision := tx.Statement.Dest.(*model.ArticleRevision); loadingRevision && tx.Statement.Table == "article_revision" && tx.Error == nil {
					pause()
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				resume()
				requests.Wait()
				require.NoError(t, db.Callback().Query().Remove(hook))
			}()
			updated := make(chan *httptest.ResponseRecorder, 1)
			requests.Go(func() { updated <- postRequest("/admin/v1/article/update", &updateBody) })
			awaitFileQuery(t, oldSnapshot)

			remove := mustJSONBody(t, map[string]uint{"id": tag.ID})
			deleted := decodeResult(t, postRequest("/admin/v1/article-tag/delete", &remove))
			require.Equal(t, e.SUCCESS, deleted.Code, deleted.Msg)
			replacement := model.Tag{Name: tag.Name, BusinessType: tag.BusinessType, Status: replacementStatus, Sort: 5}
			require.NoError(t, db.Create(&replacement).Error)
			resume()
			result := awaitArticleTagResult(t, updated)
			if replacementStatus == 0 {
				require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
				require.Equal(t, "不能新增停用的文章标签", result.Msg)
				var unchanged model.Article
				require.NoError(t, db.First(&unchanged, uint(info["id"].(float64))).Error)
				require.EqualValues(t, info["version"], unchanged.Version)
			} else {
				requireArticleTagRevision(t, db, result, model.ArticleTaxon{ID: replacement.ID, Name: replacement.Name})
			}
			var stored model.Tag
			require.NoError(t, db.First(&stored, replacement.ID).Error)
			require.Equal(t, replacement.Status, stored.Status)
			require.Equal(t, replacement.Sort, stored.Sort)
		})
	}
}

func TestArticleMixedTagsReadRenamedTagFromOldSnapshot(t *testing.T) {
	requireWritableDB(t)
	db := schemaReviewDB(t)
	for _, status := range []uint8{1, 0} {
		scenario := "enabled"
		if status == 0 {
			scenario = "disabled"
		}
		t.Run(scenario, func(t *testing.T) {
			tag, title := articleTagLockFixture(t, db)
			name := uniqueCompactTestName("new_tag_snapshot")
			t.Cleanup(func() {
				require.NoError(t, db.Unscoped().Where("business_type = ? AND name = ?", tag.BusinessType, name).Delete(&model.Tag{}).Error)
			})
			fields := map[string]any{"dept_id": 1, "title": title, "content": "草稿"}
			body := mustJSONBody(t, fields)
			created := decodeResult(t, postRequest("/admin/v1/article/create", &body))
			require.Equal(t, e.SUCCESS, created.Code, created.Msg)
			info := created.Data.(map[string]any)
			fields["id"], fields["version"] = info["id"], info["version"]
			fields["tag_ids"], fields["tag_names"] = []uint{tag.ID}, []string{name}
			updateBody := mustJSONBody(t, fields)

			snapshot, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			pause := sync.OnceFunc(func() {
				close(snapshot)
				<-release
			})
			const hook = "test:mixed_tags_after_old_snapshot"
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
				if _, loadingRevision := tx.Statement.Dest.(*model.ArticleRevision); loadingRevision && tx.Statement.Table == "article_revision" && tx.Error == nil {
					pause()
				}
			}))
			var requests sync.WaitGroup
			defer func() {
				resume()
				requests.Wait()
				require.NoError(t, db.Callback().Query().Remove(hook))
			}()
			updated := make(chan *httptest.ResponseRecorder, 1)
			requests.Go(func() { updated <- postRequest("/admin/v1/article/update", &updateBody) })
			awaitFileQuery(t, snapshot)

			renameBody := mustJSONBody(t, map[string]any{"id": tag.ID, "name": name, "status": status})
			renamed := decodeResult(t, postRequest("/admin/v1/article-tag/update", &renameBody))
			require.Equal(t, e.SUCCESS, renamed.Code, renamed.Msg)
			resume()
			result := awaitArticleTagResult(t, updated)
			if status == 0 {
				require.Equal(t, e.InvalidParameter, result.Code, result.Msg)
				require.Equal(t, "不能新增停用的文章标签", result.Msg)
				var article model.Article
				require.NoError(t, db.First(&article, uint(info["id"].(float64))).Error)
				require.EqualValues(t, info["version"], article.Version)
				return
			}
			requireArticleTagRevision(t, db, result, model.ArticleTaxon{ID: tag.ID, Name: name})
		})
	}
}

func articleTagLockFixture(t *testing.T, db *gorm.DB) (model.Tag, string) {
	t.Helper()
	tag := model.Tag{
		Name: uniqueCompactTestName("tag_lock"), BusinessType: model.TagBusinessTypeArticle, Status: 1,
	}
	title := uniqueCompactTestName("article_tag_lock")
	require.NoError(t, db.Create(&tag).Error)
	t.Cleanup(func() {
		var ids []uint
		require.NoError(t, db.Model(&model.ArticleRevision{}).Where("title = ?", title).Distinct("article_id").Pluck("article_id", &ids).Error)
		if len(ids) != 0 {
			require.NoError(t, db.Where("article_id IN ?", ids).Delete(&model.ArticleEvent{}).Error)
			require.NoError(t, db.Where("article_id IN ?", ids).Delete(&model.ArticleRevision{}).Error)
			require.NoError(t, db.Delete(&model.Article{}, ids).Error)
		}
		require.NoError(t, db.Unscoped().Where("business_type = ? AND name = ?", tag.BusinessType, tag.Name).Delete(&model.Tag{}).Error)
	})
	return tag, title
}

func awaitArticleTagResult(t *testing.T, done <-chan *httptest.ResponseRecorder) *response.Result {
	t.Helper()
	select {
	case rec := <-done:
		return decodeResult(t, rec)
	case <-time.After(6 * time.Second):
		t.Fatal("文章标签请求没有完成")
		return nil
	}
}

func requireArticleTagRevision(t *testing.T, db *gorm.DB, result *response.Result, labels ...model.ArticleTaxon) {
	t.Helper()
	require.Equal(t, e.SUCCESS, result.Code, result.Msg)
	var article model.Article
	require.NoError(t, db.First(&article, uint(result.Data.(map[string]any)["id"].(float64))).Error)
	var revision model.ArticleRevision
	require.NoError(t, db.First(&revision, article.CurrentRevisionID).Error)
	require.Equal(t, labels, []model.ArticleTaxon(revision.Tags))
}
