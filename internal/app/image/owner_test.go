package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

const thirdProject = "third"

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L833-L861
func (s *imagePolicySuite) TestAdministratorChangesOwner() {
	admin := caller(thirdProject, "admin")

	updated, err := s.service.Update(admin, s.private.ID, app.ImageUpdate{Owner: &app.Owner{ProjectID: memberConsumer}})
	s.Require().NoError(err)
	_, formerErr := s.service.GetDetail(asMember(memberOwner), s.private.ID)
	shown, newErr := s.service.GetDetail(asMember(memberConsumer), s.private.ID)
	renamed, modifyErr := s.service.Update(asMember(memberConsumer), s.private.ID, app.ImageUpdate{Name: new(string)})

	s.Equal(memberConsumer, updated.ProjectID)
	s.True(updated.UpdatedAt.After(s.private.UpdatedAt))
	s.ErrorIs(formerErr, app.ErrImageNotFound)
	s.Require().NoError(newErr)
	s.Equal(memberConsumer, shown.ProjectID)
	s.NoError(modifyErr)
	s.Empty(renamed.Name)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L850-L852
func (s *imagePolicySuite) TestNonAdministratorCannotChangeOwner() {
	change := app.ImageUpdate{Owner: &app.Owner{ProjectID: memberConsumer}}
	baseline, err := s.service.GetDetail(asMember(memberOwner), s.private.ID)
	s.Require().NoError(err)

	_, ownerErr := s.service.Update(asMember(memberOwner), s.private.ID, change)
	_, readerErr := s.service.Update(caller(memberConsumer, "reader"), s.public.ID, change)
	_, serviceErr := s.service.Update(caller(memberOwner, "service"), s.private.ID, change)
	_, hiddenErr := s.service.Update(asMember(memberConsumer), s.private.ID, change)
	current, err := s.service.GetDetail(asMember(memberOwner), s.private.ID)

	s.ErrorIs(ownerErr, app.ErrOwnerUpdateForbidden)
	s.EqualError(ownerErr, "Owner can't be updated by non admin.")
	s.ErrorIs(readerErr, app.ErrOwnerUpdateForbidden)
	s.ErrorIs(serviceErr, app.ErrOwnerUpdateForbidden)
	s.ErrorIs(hiddenErr, app.ErrImageNotFound)
	s.Require().NoError(err)
	s.Equal(baseline, current)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1023-L1025
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/utils.py#L44-L73
func (s *imagePolicySuite) TestAdministratorClearsOwner() {
	admin := caller(thirdProject, "admin")

	cleared, err := s.service.Update(admin, s.private.ID, app.ImageUpdate{Owner: &app.Owner{Null: true}})
	s.Require().NoError(err)
	emptied, emptyErr := s.service.Update(admin, s.shared.ID, app.ImageUpdate{Owner: &app.Owner{}})
	_, privateErr := s.service.GetDetail(asMember(memberOwner), s.private.ID)
	shared, sharedErr := s.service.GetDetail(caller(thirdProject, "reader"), s.shared.ID)
	_, modifyErr := s.service.Update(asMember(memberOwner), s.shared.ID, app.ImageUpdate{Name: new(string)})

	s.Empty(cleared.ProjectID)
	s.Require().NoError(emptyErr)
	s.Empty(emptied.ProjectID)
	s.ErrorIs(privateErr, app.ErrImageConcealed)
	s.Require().NoError(sharedErr)
	s.Equal(s.shared.ID, shared.ID)
	s.EqualError(modifyErr, "You are not authorized to complete modify_image action.")
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py#L101-L344
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1425-L1445
func (s *imagePolicySuite) TestMembersSurviveOwnerChange() {
	admin := caller("admin-project", "admin")
	_, err := s.service.UpdateMember(asMember(memberConsumer), s.shared.ID, memberConsumer, domain.MemberAccepted)
	s.Require().NoError(err)

	_, err = s.service.Update(admin, s.shared.ID, app.ImageUpdate{Owner: &app.Owner{ProjectID: thirdProject}})
	s.Require().NoError(err)
	members, listErr := s.service.ListMembers(asMember(thirdProject), s.shared.ID)
	added, addErr := s.service.AddMember(asMember(thirdProject), s.shared.ID, "fourth")
	consumerView, consumerErr := s.service.GetDetail(asMember(memberConsumer), s.shared.ID)
	page, pageErr := s.service.GetListPage(asMember(memberConsumer), app.PageOptions{Limit: -1})
	_, formerErr := s.service.ListMembers(asMember(memberOwner), s.shared.ID)

	s.Require().NoError(listErr)
	s.Require().Len(members, 1)
	s.Equal(memberConsumer, members[0].MemberID)
	s.Equal(domain.MemberAccepted, members[0].Status)
	s.Require().NoError(addErr)
	s.Equal(domain.MemberPending, added.Status)
	s.Require().NoError(consumerErr)
	s.Equal(thirdProject, consumerView.ProjectID)
	s.Require().NoError(pageErr)
	listed := make([]string, 0, len(page.Images))
	for _, image := range page.Images {
		listed = append(listed, image.ID)
	}
	s.Contains(listed, s.shared.ID)
	s.ErrorIs(formerErr, app.ErrImageNotFound)
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/policy.py#L246-L264
func (s *imagePolicySuite) TestCreateWithOwner() {
	foreign := &app.Owner{ProjectID: memberConsumer}

	adminImage, adminErr := s.service.CreateImage(caller(thirdProject, "admin"), app.CreateOptions{
		Name: "assigned", Owner: foreign,
	})
	ownImage, ownErr := s.service.CreateImage(asMember(memberOwner), app.CreateOptions{
		Name: "own", Owner: &app.Owner{ProjectID: memberOwner},
	})
	_, foreignErr := s.service.CreateImage(asMember(memberOwner), app.CreateOptions{Name: "foreign", Owner: foreign})
	_, nullErr := s.service.CreateImage(asMember(memberOwner), app.CreateOptions{
		Name: "null", Owner: &app.Owner{Null: true},
	})
	_, readerErr := s.service.CreateImage(caller(memberOwner, "reader"), app.CreateOptions{
		Name: "reader", Owner: &app.Owner{ProjectID: memberOwner},
	})

	s.Require().NoError(adminErr)
	s.Equal(memberConsumer, adminImage.ProjectID)
	s.Require().NoError(ownErr)
	s.Equal(memberOwner, ownImage.ProjectID)
	s.EqualError(foreignErr, "You are not permitted to create images owned by 'consumer'")
	s.EqualError(nullErr, "You are not permitted to create images owned by 'None'")
	s.EqualError(readerErr, "You are not authorized to complete add_image action.")
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L775-L790
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1840-L1873
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/db/sqlalchemy/api.py#L1968-L1983
func TestAdministratorReadsTasksOfEveryProject(t *testing.T) {
	newID := sequentialIDs(
		"00000001-0000-4000-8000-000000000000", "00000002-0000-4000-8000-000000000000",
		"00000003-0000-4000-8000-000000000000",
	)
	seed := domain.Image{ID: "seed", ProjectID: "owner"}
	now := time.Date(2026, time.December, 3, 4, 5, 6, 0, time.UTC)
	service := app.New(seed, func() time.Time { return now }, "", newID)
	queued, err := service.Create(seed.ProjectID, app.CreateOptions{
		Name: "import", ContainerFormat: domain.ContainerFormatBare, DiskFormat: domain.DiskFormatQCOW2,
	})
	require.NoError(t, err)
	require.NoError(t, service.Stage(asMember(seed.ProjectID), queued.ID, qcow2Data("bytes")))
	require.NoError(t, service.Import(asMember(seed.ProjectID), queued.ID, app.ImportCaller{UserID: "user"}))
	admin := caller("admin-project", "admin")

	tasks, adminErr := service.ImageTasks(admin, queued.ID)
	_, err = service.Update(admin, queued.ID, app.ImageUpdate{Owner: &app.Owner{ProjectID: "successor"}})
	require.NoError(t, err)
	successor, successorErr := service.ImageTasks(asMember("successor"), queued.ID)
	afterChange, afterErr := service.ImageTasks(admin, queued.ID)

	require.NoError(t, adminErr)
	require.Len(t, tasks, 1)
	assert.Equal(t, seed.ProjectID, tasks[0].Owner)
	assert.Equal(t, "user", tasks[0].UserID)
	require.NoError(t, successorErr)
	assert.Empty(t, successor)
	require.NoError(t, afterErr)
	assert.Equal(t, tasks, afterChange)
}
