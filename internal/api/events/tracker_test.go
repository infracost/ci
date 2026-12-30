package events_test

import (
	"context"
	"testing"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/ci/v2/internal/api/events"
	"github.com/infracost/ci/v2/internal/api/events/mocks"
	"github.com/stretchr/testify/require"
)

func TestTrackerFlattensPropertiesIntoSortedPairs(t *testing.T) {
	client := mocks.NewMockClient(t)
	policySlug := "aws-gp2-volumes"
	client.EXPECT().Push(context.Background(), "cloud-issue-fixed", []any{
		"orgId", "org-1",
		"policyId", "fp-1",
		"policySlug", "aws-gp2-volumes",
		"projectName", "p",
		"repoId", "repo-1",
		"resourceAddress", "aws_ebs_volume.old",
		"type", "finops-policy",
	}).Return().Once()

	err := analytics.TrackCloudIssueFixed(context.Background(), events.NewTracker(client), analytics.CloudIssueFixedProperties{
		OrgId:           "org-1",
		PolicyId:        "fp-1",
		PolicySlug:      &policySlug,
		Type:            analytics.CloudIssueFixedType_FinopsPolicy,
		RepoId:          "repo-1",
		ProjectName:     "p",
		ResourceAddress: "aws_ebs_volume.old",
	})

	require.NoError(t, err)
}

func TestTrackerDropsUnmarshalableProperties(t *testing.T) {
	client := mocks.NewMockClient(t)

	err := events.NewTracker(client).Track(context.Background(), analytics.EventInfracostError, map[string]any{"error": func() {}})

	require.NoError(t, err)
}
