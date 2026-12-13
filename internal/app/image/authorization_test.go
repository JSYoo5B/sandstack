package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/policies/image.py
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py
type imagePolicySuite struct {
	suite.Suite
	service   *app.Service
	private   domain.Image
	shared    domain.Image
	public    domain.Image
	community domain.Image
}

func TestImagePolicy(t *testing.T) {
	suite.Run(t, new(imagePolicySuite))
}

func caller(projectID string, roles ...string) app.Caller {
	return app.Caller{ProjectID: projectID, Roles: roles}
}

func (s *imagePolicySuite) SetupTest() {
	ids := []string{
		"00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000",
		"00000003-0000-4000-8000-000000000000", "00000004-0000-4000-8000-000000000000",
		"00000005-0000-4000-8000-000000000000", "00000006-0000-4000-8000-000000000000",
	}
	now := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	s.private = domain.Image{
		ID: "00000000-0000-4000-8000-000000000000", ProjectID: memberOwner, Name: "private",
		Visibility: domain.VisibilityPrivate, ContainerFormat: domain.ContainerFormatBare,
		DiskFormat: domain.DiskFormatRaw, CreatedAt: now, UpdatedAt: now,
	}
	s.service = app.New(s.private, func() time.Time {
		now = now.Add(time.Minute)
		return now
	}, "private data", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	create := func(name, visibility string) domain.Image {
		image, err := s.service.Create(memberOwner, app.CreateOptions{Name: name, Visibility: visibility})
		s.Require().NoError(err)
		return image
	}
	s.shared = create("shared", domain.VisibilityShared)
	s.community = create("community", domain.VisibilityCommunity)
	public, err := s.service.CreateImage(caller(memberOwner, "admin"), app.CreateOptions{
		Name: "public", Visibility: domain.VisibilityPublic,
	})
	s.Require().NoError(err)
	s.public = public
	_, err = s.service.AddMember(asMember(memberOwner), s.shared.ID, memberConsumer)
	s.Require().NoError(err)
}

func (s *imagePolicySuite) TestReaderReadsButCannotWrite() {
	reader := caller(memberOwner, "reader")

	shown, showErr := s.service.GetDetail(reader, s.private.ID)
	page, listErr := s.service.GetListPage(reader, app.PageOptions{Limit: -1})
	_, createErr := s.service.CreateImage(reader, app.CreateOptions{Name: "new"})
	_, updateErr := s.service.Update(reader, s.private.ID, app.ImageUpdate{Name: new(string)})
	deleteErr := s.service.DeleteImage(reader, s.private.ID)
	_, downloadErr := s.service.CheckDownload(reader, s.private.ID)
	tagErr := s.service.AddTag(reader, s.private.ID, "tag")
	deactivateErr := s.service.Deactivate(reader, s.private.ID)
	_, memberErr := s.service.AddMember(reader, s.shared.ID, "another")

	s.Require().NoError(showErr)
	s.Require().NoError(listErr)
	s.Equal(s.private.ID, shown.ID)
	s.Len(page.Images, 4)
	s.assertForbidden("add_image", createErr)
	s.assertForbidden("modify_image", updateErr)
	s.assertForbidden("delete_image", deleteErr)
	s.assertForbidden("download_image", downloadErr)
	s.assertForbidden("modify_image", tagErr)
	s.assertForbidden("deactivate", deactivateErr)
	s.assertForbidden("add_member", memberErr)
	s.ErrorIs(memberErr, app.ErrMemberForbidden)
}

func (s *imagePolicySuite) TestCallerWithoutReaderRoleCannotSeeImages() {
	service := caller(memberOwner, "service")

	_, showErr := s.service.GetDetail(service, s.private.ID)
	_, listErr := s.service.GetListPage(service, app.PageOptions{Limit: -1})
	_, tasksErr := s.service.ImageTasks(service, s.private.ID)
	_, updateErr := s.service.Update(service, s.private.ID, app.ImageUpdate{Name: new(string)})
	public := domain.VisibilityPublic
	_, publicizeErr := s.service.Update(service, s.private.ID, app.ImageUpdate{Visibility: &public})
	_, membersErr := s.service.ListMembers(service, s.shared.ID)

	s.ErrorIs(showErr, app.ErrImageConcealed)
	s.assertForbidden("get_images", listErr)
	s.ErrorIs(tasksErr, app.ErrImageConcealed)
	s.ErrorIs(updateErr, app.ErrImageConcealed)
	s.assertForbidden("publicize_image", publicizeErr)
	s.ErrorIs(membersErr, app.ErrImageConcealed)
}

func (s *imagePolicySuite) TestMemberOfAnotherProjectIsRefusedOnVisibleImages() {
	other := asMember(memberStranger)
	community := domain.VisibilityCommunity
	public := domain.VisibilityPublic

	_, modifyErr := s.service.Update(other, s.public.ID, app.ImageUpdate{Name: new(string)})
	_, communitizeErr := s.service.Update(other, s.public.ID, app.ImageUpdate{Visibility: &community})
	_, publicizeErr := s.service.Update(other, s.community.ID, app.ImageUpdate{Visibility: &public})
	_, privateErr := s.service.GetDetail(other, s.private.ID)
	_, downloadErr := s.service.CheckDownload(other, s.public.ID)

	s.assertForbidden("modify_image", modifyErr)
	s.assertForbidden("communitize_image", communitizeErr)
	s.assertForbidden("publicize_image", publicizeErr)
	s.ErrorIs(publicizeErr, app.ErrImagePublicize)
	s.ErrorIs(privateErr, app.ErrImageNotFound)
	s.NoError(downloadErr)
}

func (s *imagePolicySuite) TestAdminActsOnAnotherProjectsImages() {
	admin := caller(memberStranger, "admin", "member", "reader")
	require.NoError(s.T(), s.service.SetDeactivated(s.private.ID, true))
	name := "renamed"

	shown, showErr := s.service.GetDetail(admin, s.private.ID)
	page, listErr := s.service.GetListPage(admin, app.PageOptions{Limit: -1})
	_, downloadErr := s.service.CheckDownload(admin, s.private.ID)
	updated, updateErr := s.service.Update(admin, s.shared.ID, app.ImageUpdate{Name: &name})
	members, membersErr := s.service.ListMembers(admin, s.shared.ID)
	accepted, acceptErr := s.service.UpdateMember(admin, s.shared.ID, memberConsumer, domain.MemberAccepted)
	_, memberDownloadErr := s.service.CheckDownload(asMember(memberOwner), s.private.ID)

	s.Require().NoError(showErr)
	s.Require().NoError(listErr)
	s.Require().NoError(updateErr)
	s.Require().NoError(membersErr)
	s.Require().NoError(acceptErr)
	s.Equal(s.private.ID, shown.ID)
	s.ElementsMatch(
		[]string{s.private.ID, s.shared.ID, s.public.ID},
		[]string{page.Images[0].ID, page.Images[1].ID, page.Images[2].ID},
	)
	s.Len(page.Images, 3)
	s.NoError(downloadErr)
	s.Equal(name, updated.Name)
	s.Len(members, 1)
	s.Equal(domain.MemberAccepted, accepted.Status)
	s.ErrorIs(memberDownloadErr, app.ErrImageDeactivated)
	s.NoError(s.service.DeleteImage(admin, s.community.ID))
}

func (s *imagePolicySuite) TestMemberPoliciesFollowTheImageMemberTarget() {
	readerConsumer := caller(memberConsumer, "reader")

	_, readerAcceptErr := s.service.UpdateMember(readerConsumer, s.shared.ID, memberConsumer, domain.MemberAccepted)
	readerMember, readerShowErr := s.service.GetMember(readerConsumer, s.shared.ID, memberConsumer)
	_, ownerAcceptErr := s.service.UpdateMember(asMember(memberOwner), s.shared.ID, memberConsumer, domain.MemberAccepted)
	consumerRemoveErr := s.service.RemoveMember(asMember(memberConsumer), s.shared.ID, memberConsumer)
	accepted, acceptErr := s.service.UpdateMember(asMember(memberConsumer), s.shared.ID, memberConsumer, domain.MemberAccepted)

	s.Require().NoError(readerShowErr)
	s.Require().NoError(acceptErr)
	s.assertForbidden("modify_member", readerAcceptErr)
	s.Equal(memberConsumer, readerMember.MemberID)
	s.assertForbidden("modify_member", ownerAcceptErr)
	s.assertForbidden("delete_member", consumerRemoveErr)
	s.Equal(domain.MemberAccepted, accepted.Status)
}

func (s *imagePolicySuite) TestCreateChecksOwnershipAndVisibilityPolicies() {
	_, memberPublicErr := s.service.CreateImage(asMember(memberOwner), app.CreateOptions{
		Name: "public", Visibility: domain.VisibilityPublic,
	})
	community, communityErr := s.service.CreateImage(asMember(memberOwner), app.CreateOptions{
		Name: "community", Visibility: domain.VisibilityCommunity,
	})

	s.assertForbidden("publicize_image", memberPublicErr)
	s.Require().NoError(communityErr)
	s.Equal(memberOwner, community.ProjectID)
	s.Equal(domain.VisibilityCommunity, community.Visibility)
}

func (s *imagePolicySuite) TestImportInfoDetailRequiresAdminOrServiceRole() {
	memberErr := s.service.CheckImportInfoDetail(asMember(memberOwner))

	s.assertForbidden("import_info_detail", memberErr)
	s.NoError(s.service.CheckImportInfoDetail(caller(memberOwner, "service")))
	s.NoError(s.service.CheckImportInfoDetail(caller(memberOwner, "admin")))
}

func (s *imagePolicySuite) assertForbidden(action string, err error) {
	var forbidden *app.ForbiddenError
	if assert.ErrorAs(s.T(), err, &forbidden) {
		s.Equal(action, forbidden.Action)
		s.EqualError(err, "You are not authorized to complete "+action+" action.")
	}
}
