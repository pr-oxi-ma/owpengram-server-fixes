package files

import (
	"context"
	"os"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/freeze"
)

func TestRestartFreezeEmojiDoesNotForceStickerImport(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	media := newFakeMediaStore()
	svc := NewService(media, local, 2)
	stats, err := svc.SeedFreezeEmoji(ctx)
	if err != nil || !stats.Imported {
		t.Fatalf("seed freeze: %+v, %v", stats, err)
	}
	if stale, err := svc.stickerSetDocumentsNeedSeedRepair(ctx); err != nil || stale {
		t.Fatalf("bundled freeze: stale=%v err=%v", stale, err)
	}
	doc, ok, err := media.GetDocument(ctx, freeze.DocumentID)
	if !ok || err != nil {
		t.Fatal("missing freeze emoji", err)
	}
	doc.ID = 100
	if err := media.PutDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if stale, err := svc.documentsNeedSeedRepair(ctx, []int64{doc.ID}); err != nil || !stale {
		t.Fatalf("ordinary missing attribute: stale=%v err=%v", stale, err)
	}
}

func TestRestartBatchesThumbnailChecks(t *testing.T) {
	ctx := context.Background()
	media := &countingMediaStore{fakeMediaStore: newFakeMediaStore()}
	svc := NewService(media, nil, 2)
	doc := domain.Document{ID: 5, Thumbs: []domain.PhotoSize{{Type: "m", Kind: domain.PhotoSizeKindCached, Bytes: []byte("test")}}}
	if err := media.PutDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	if stale, err := svc.documentsNeedSeedRepair(ctx, []int64{5}); err != nil || !stale {
		t.Fatalf("missing thumbnail stale=%v err=%v", stale, err)
	}
	if err := media.PutFileBlob(ctx, domain.FileBlob{LocationKey: "doc:5:m", Size: 4}); err != nil {
		t.Fatal(err)
	}
	if stale, err := svc.documentsNeedSeedRepair(ctx, []int64{5}); err != nil || stale {
		t.Fatalf("valid thumbnail stale=%v err=%v", stale, err)
	}
	if media.getBlobCalls != 0 {
		t.Fatal("used per-thumbnail database lookup")
	}
}

func TestRestartFetchesS3OnDemand(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key, err := local.Put(ctx, []byte("example"))
	if err != nil {
		t.Fatal(err)
	}
	media := newFakeMediaStore()
	if err := media.PutDocument(ctx, domain.Document{ID: 100, Size: 7}); err != nil {
		t.Fatal(err)
	}
	if err := media.PutFileBlob(ctx, domain.FileBlob{LocationKey: "doc:100", Backend: domain.MediaBackendS3, ObjectKey: key, Size: 7}); err != nil {
		t.Fatal(err)
	}
	if err := media.PutStickerSet(ctx, domain.StickerSet{ID: 101, Kind: domain.StickerSetKindStickers, DocumentIDs: []int64{100}}); err != nil {
		t.Fatal(err)
	}
	blob := &countingBlobBackend{BlobBackend: fakeNamedBackend{BlobBackend: local, name: "s3"}}
	svc := NewService(media, blob, 2)
	stats, err := svc.WarmCaches(ctx)
	if err != nil || stats.Documents != 1 || stats.Blobs != 0 || blob.getRangeCalls != 0 {
		t.Fatalf("warmup stats=%+v reads=%d err=%v", stats, blob.getRangeCalls, err)
	}
	for i := 0; i < 2; i++ {
		data, ok, err := svc.GetFile(ctx, domain.FileDownloadRequest{LocationKey: "doc:100", Limit: 7})
		if err != nil || !ok || string(data.Bytes) != "example" {
			t.Fatalf("read ok=%v err=%v", ok, err)
		}
	}
	if blob.getRangeCalls != 1 {
		t.Fatalf("reads=%d want 1", blob.getRangeCalls)
	}
}

// Exercise the same ordering as cmd/telesrv with persisted records and cold caches.
func TestRestartBundledMedia(t *testing.T) {
	dir := os.Getenv("TELESRV_BUNDLED_STICKER_SEED_DIR")
	if dir == "" {
		t.Skip("set TELESRV_BUNDLED_STICKER_SEED_DIR to data/sticker-seed")
	}
	ctx := context.Background()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	media := newFakeMediaStore()
	remote := &countingBlobBackend{BlobBackend: fakeNamedBackend{BlobBackend: local, name: "s3"}}
	for run := 1; run <= 2; run++ {
		svc := NewService(media, remote, 2)
		stats, err := svc.SeedMedia(ctx, dir, 300)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SeedFreezeEmoji(ctx); err != nil {
			t.Fatal(err)
		}
		remote.getRangeCalls = 0
		warm, err := svc.WarmCaches(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("start %d: imported %d sets, %d documents, %d blobs; warmed %d document records, %d S3 reads", run, stats.StickerSets, stats.Documents, stats.Blobs, warm.Documents, remote.getRangeCalls)
		if run == 1 && stats.StickerSets == 0 {
			t.Fatal("empty fixture")
		}
		if run == 2 && (stats.StickerSets != 0 || remote.getRangeCalls != 0 || warm.Documents == 0) {
			t.Fatal("restart should retain metadata and skip unchanged imports and remote prefetch")
		}
	}
}
