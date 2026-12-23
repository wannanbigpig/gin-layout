package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestRootFileSearchIncludesVisibleDescendantsInListAndExport(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	parent := model.UploadFileFolder{Name: "first", LogicalPath: "/first"}
	require.NoError(t, db.Create(&parent).Error)
	child := model.UploadFileFolder{ParentID: parent.ID, Name: "second", LogicalPath: "/first/second"}
	hidden := model.UploadFileFolder{Name: "hidden", LogicalPath: "/hidden", IsHidden: global.Yes}
	require.NoError(t, db.Create(&child).Error)
	require.NoError(t, db.Create(&hidden).Error)
	require.NoError(t, db.Create(&[]model.UploadFiles{
		{FolderID: child.ID, OriginName: "report.csv"},
		{FolderID: hidden.ID, OriginName: "report.csv"},
		{OriginName: "other.txt"},
	}).Error)
	root := uint(0)
	params := &form.FileResourceList{
		Paginate: form.Paginate{Page: 1, PerPage: 10}, FolderID: &root, OriginName: "report", IncludeSubfolder: global.Yes,
	}
	svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	page, err := svc.List(params)
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
	hasRows, err := svc.HasFileListExportRows(context.Background(), params)
	require.NoError(t, err)
	require.True(t, hasRows)
	content, _, err := svc.GenerateFileListExportCSV(params)
	require.NoError(t, err)
	rows, err := csv.NewReader(bytes.NewReader(content)).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, fmt.Sprint(child.ID), rows[1][9])

	params.IncludeSubfolder = global.No
	page, err = svc.List(params)
	require.NoError(t, err)
	require.Zero(t, page.Total)
}

// TestStreamFileListExportCSVMatchesListHiddenFilterAndUsesStableCursor 同一创建时间的文件跨批次导出时，CSV 行数应与隐藏目录筛选条件一致。
func TestStreamFileListExportCSVMatchesListHiddenFilterAndUsesStableCursor(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	hidden := model.UploadFileFolder{Name: "hidden", LogicalPath: "/hidden", IsHidden: global.Yes}
	if err := db.Create(&hidden).Error; err != nil {
		t.Fatalf("create hidden folder failed: %v", err)
	}
	nested := model.UploadFileFolder{ParentID: hidden.ID, Name: "nested", LogicalPath: "/hidden/nested"}
	if err := db.Create(&nested).Error; err != nil {
		t.Fatalf("create nested folder failed: %v", err)
	}
	createdAt := time.Now().Truncate(time.Second)
	rows := make([]model.UploadFiles, 0, fileListExportBatchSize+5)
	for i := 0; i < fileListExportBatchSize+4; i++ {
		rows = append(rows, model.UploadFiles{
			OriginName: fmt.Sprintf("visible-%04d.txt", i),
			UUID:       fmt.Sprintf("%032x", i+1), FileType: model.FileTypeText, MimeType: "text/plain",
			StorageDriver: model.StorageDriverLocal, StorageStatus: model.StorageStatusStored,
		})
		rows[len(rows)-1].CreatedAt.Time = createdAt
	}
	rows = append(rows, model.UploadFiles{
		FolderID: nested.ID, OriginName: "hidden.txt", UUID: fmt.Sprintf("%032x", len(rows)+1),
		FileType: model.FileTypeText, MimeType: "text/plain", StorageDriver: model.StorageDriverLocal,
		StorageStatus: model.StorageStatusStored,
	})
	rows[len(rows)-1].CreatedAt.Time = createdAt
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("create export rows failed: %v", err)
	}

	service := NewFileResourceServiceWithDeps(FileResourceServiceDeps{DB: db})
	var output bytes.Buffer
	params := &form.FileResourceList{Limit: len(rows)}
	if err := service.StreamFileListExportCSV(context.Background(), params, &output, nil); err != nil {
		t.Fatalf("stream export failed: %v", err)
	}
	records, err := csv.NewReader(bytes.NewReader(output.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("read exported csv failed: %v", err)
	}
	if got, want := len(records), fileListExportBatchSize+5; got != want {
		t.Fatalf("expected header plus %d visible rows, got %d records", want-1, got)
	}

	includeHidden := uint8(global.Yes)
	params.IncludeHidden = &includeHidden
	output.Reset()
	if err := service.StreamFileListExportCSV(context.Background(), params, &output, nil); err != nil {
		t.Fatalf("stream export including hidden failed: %v", err)
	}
	records, err = csv.NewReader(bytes.NewReader(output.Bytes())).ReadAll()
	if err != nil {
		t.Fatalf("read hidden export csv failed: %v", err)
	}
	if got, want := len(records), fileListExportBatchSize+6; got != want {
		t.Fatalf("expected header plus all %d rows, got %d records", want-1, got)
	}
}
