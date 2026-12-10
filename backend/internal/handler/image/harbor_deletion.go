package image

import (
	"context"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/utils"
)

const harborReferenceConcurrency = 6

func (mgr *ImagePackMgr) deleteHarborVersion(
	tx *gorm.DB, username string, target DeleteHarborImageRequest, buildName string,
) error {
	ctx := tx.Statement.Context
	err := mgr.imageRegistry.DeleteProjectImage(ctx, username, target.Repository, target.Digest, target.Tag)
	if err != nil && !imageregistry.IsArtifactNotFound(err) {
		return bizerr.Internal.ThirdPartyApiError.Wrap(err, "Harbor did not confirm deletion. Retry after checking the target.")
	}
	base := strings.TrimPrefix(mgr.imageRegistry.GetHarborIP(), "https://") + "/user-" + username + "/" + target.Repository
	if target.Tag != "" && err != nil {
		// The artifact-scoped tag delete also returns 404 when a tag has moved.
		exists, lookupErr := mgr.imageRegistry.ProjectImageExists(ctx, username, target.Repository, target.Tag)
		if lookupErr != nil {
			return bizerr.Internal.ThirdPartyApiError.Wrap(lookupErr, "Unable to verify the Harbor tag after deletion.")
		}
		if exists {
			return bizerr.Conflict.ResourceStatusError.New("The tag now points to another version. Refresh the repository.")
		}
	}
	return mgr.removeMissingHarborRegistrations(tx, base, target.Tag, buildName)
}

func (mgr *ImagePackMgr) removeMissingHarborRegistrations(tx *gorm.DB, base, tag, buildName string) error {
	var registrations []model.Image
	q := tx.Select("id", "image_link", "image_pack_name")
	if tag != "" {
		q = q.Where("image_link = ?", base+":"+tag)
	} else {
		// Read the repository's remaining references on retries too, when Harbor
		// no longer has the deleted artifact or its former tags.
		q = q.Where("substr(image_link, 1, ?) IN (?, ?)", len(base)+1, base+":", base+"@")
	}
	if err := q.Find(&registrations).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Unable to read affected image registrations.")
	}
	links := make([]string, 0, len(registrations))
	for i := range registrations {
		links = append(links, registrations[i].ImageLink)
	}
	missing, err := mgr.missingHarborLinks(tx.Statement.Context, links)
	if err != nil {
		return bizerr.Internal.ThirdPartyApiError.Wrap(err, "Harbor deletion may have succeeded. Retry to update the image list.")
	}
	ids := make([]uint, 0, len(registrations))
	for i := range registrations {
		record := &registrations[i]
		if missing[record.ImageLink] || (buildName != "" && record.ImagePackName != nil && *record.ImagePackName == buildName) {
			ids = append(ids, record.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	for _, table := range []any{&model.ImageUser{}, &model.ImageAccount{}} {
		if err := tx.Where("image_id IN ?", ids).Delete(table).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to remove shares for deleted registry references.")
		}
	}
	if err := tx.Delete(&model.Image{}, ids).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Unable to remove invalid image registrations.")
	}
	return nil
}

func (mgr *ImagePackMgr) missingHarborLinks(ctx context.Context, links []string) (map[string]bool, error) {
	missing := make(map[string]bool)
	if len(links) == 0 {
		return missing, nil
	}
	registry := strings.TrimPrefix(mgr.imageRegistry.GetHarborIP(), "https://")
	seen := make(map[string]bool)
	var mu sync.Mutex
	var group errgroup.Group
	group.SetLimit(harborReferenceConcurrency)
	for _, link := range links {
		if seen[link] {
			continue
		}
		seen[link] = true
		username, repository, reference, ok := personalHarborLink(registry, link)
		if !ok {
			continue
		}
		group.Go(func() error {
			exists, err := mgr.imageRegistry.ProjectImageExists(ctx, username, repository, reference)
			if err == nil && !exists {
				mu.Lock()
				missing[link] = true
				mu.Unlock()
			}
			return err
		})
	}
	err := group.Wait()
	return missing, err
}

func personalHarborLink(registry, link string) (username, repository, reference string, ok bool) {
	if !strings.HasPrefix(link, registry+"/user-") {
		return "", "", "", false
	}
	host, project, repository, reference, err := utils.SplitImageLink(link)
	if err != nil || host != registry || !harborRepositoryPattern.MatchString(repository) {
		return "", "", "", false
	}
	username = strings.TrimPrefix(project, "user-")
	return username, repository, reference, username != "" &&
		(harborTagPattern.MatchString(reference) || harborDigestPattern.MatchString(reference))
}

func (mgr *ImagePackMgr) availableHarborImages(ctx context.Context, items []*ImageInfo) []*ImageInfo {
	links := make([]string, len(items))
	for i, item := range items {
		links[i] = item.ImageLink
	}
	missing, err := mgr.missingHarborLinks(ctx, links)
	if err != nil {
		klog.Warningf("Unable to verify some Harbor image references: %v", err)
	}
	return slices.DeleteFunc(items, func(item *ImageInfo) bool { return missing[item.ImageLink] })
}

func withHarborOwner(ctx context.Context, ownerID uint, fn func(*gorm.DB, model.User) error) error {
	return query.Q.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize deletes and version-aware imports within the same project.
		var owner model.User
		if err := tx.Select("id", "name").Clauses(clause.Locking{Strength: "UPDATE"}).First(&owner, ownerID).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Unable to lock the Harbor project owner.")
		}
		return fn(tx, owner)
	})
}
