package commands

import (
	"context"

	analytics "github.com/infracost/analytics-go"
	"github.com/infracost/ci/v2/internal/config"
	pkgscanner "github.com/infracost/cli/pkg/scanner"
	goprotoevent "github.com/infracost/go-proto/pkg/event"
	"github.com/infracost/proto/gen/go/infracost/provider"
)

// trackRun fires an "infracost-run" event with resource counts, usage info,
// and (when a previous result is available) diff counts.
func trackRun(ctx context.Context, tracker analytics.AnalyticsClient, result *config.DirectoryResult, prev *config.DirectoryResult, runSeconds float64, outputFormat string) {
	var totalResources int
	var totalSupported int
	var totalNoPrice int
	var totalUnsupported int

	supportedTypeCounts := make(map[string]int)
	unsupportedTypeCounts := make(map[string]int)

	var supportedList []string
	var unsupportedList []string

	for _, p := range result.Projects {
		for _, r := range p.Resources {
			totalResources++

			switch {
			case !r.IsSupported:
				totalUnsupported++
				unsupportedTypeCounts[r.Type]++
				unsupportedList = append(unsupportedList, r.Type)
			case r.IsFree:
				totalNoPrice++
			default:
				totalSupported++
				supportedTypeCounts[r.Type]++
				supportedList = append(supportedList, r.Type)
			}
		}
	}

	supportedCounts := countsAsAny(supportedTypeCounts)
	unsupportedCounts := countsAsAny(unsupportedTypeCounts)
	hasUsageFile := result.EstimatedUsageCounts != nil

	props := analytics.InfracostRunProperties{
		RunSeconds:                &runSeconds,
		OutputFormat:              &outputFormat,
		TotalResources:            &totalResources,
		TotalSupportedResources:   &totalSupported,
		TotalNoPriceResources:     &totalNoPrice,
		TotalUnsupportedResources: &totalUnsupported,
		SupportedResourceCounts:   &supportedCounts,
		SupportedResourcesList:    &supportedList,
		UnsupportedResourceCounts: &unsupportedCounts,
		UnsupportedResourcesList:  &unsupportedList,
		HasUsageFile:              &hasUsageFile,
	}

	if hasUsageFile {
		var totalEstimated int
		var totalUnestimated int
		var estimatedList []string
		var unestimatedList []string

		for key, count := range result.EstimatedUsageCounts {
			totalEstimated += count
			for range count {
				estimatedList = append(estimatedList, key)
			}
		}
		for key, count := range result.UnestimatedUsageCounts {
			totalUnestimated += count
			for range count {
				unestimatedList = append(unestimatedList, key)
			}
		}

		estimatedCounts := countsAsAny(result.EstimatedUsageCounts)
		unestimatedCounts := countsAsAny(result.UnestimatedUsageCounts)
		props.TotalEstimatedUsages = &totalEstimated
		props.TotalUnestimatedUsages = &totalUnestimated
		props.EstimatedUsageCounts = &estimatedCounts
		props.EstimatedUsageList = &estimatedList
		props.UnestimatedUsageCounts = &unestimatedCounts
		props.UnestimatedUsageList = &unestimatedList
	}

	if prev != nil {
		diff := computeRunDiff(result, prev)
		props.NewResourceCount = &diff.newResources
		props.ChangedResourceCount = &diff.changedResources
		props.NewIssueCount = &diff.newIssues
		props.ExistingIssueCount = &diff.existingIssues
	}

	_ = analytics.TrackInfracostRun(ctx, tracker, props)
}

// trackDiff compares head results against base results and fires a
// "cloud-issue-fixed" event for every policy violation that was present in
// base but is no longer present in head. Projects are matched by name.
func trackDiff(ctx context.Context, tracker analytics.AnalyticsClient, runParams *config.ParsedRunParameters, head *config.DirectoryResult, base *config.DirectoryResult) {
	if base == nil {
		return
	}

	prev := make(map[string]*pkgscanner.ProjectResult, len(base.Projects))
	for i := range base.Projects {
		prev[base.Projects[i].Name] = &base.Projects[i]
	}

	for i := range head.Projects {
		p := &head.Projects[i]
		// A quota-failed project has no results, so every base violation would
		// look fixed.
		if head.QuotaFailedProjects[p.Name] {
			continue
		}
		old, ok := prev[p.Name]
		if !ok {
			continue
		}
		trackFinopsDiff(ctx, tracker, runParams, p, old.FinopsResults)
		trackTaggingDiff(ctx, tracker, runParams, p, old.TagPolicyResults)
	}
}

type runDiffCounts struct {
	newResources     int
	changedResources int
	newIssues        int
	existingIssues   int
}

func computeRunDiff(current, previous *config.DirectoryResult) runDiffCounts {
	var counts runDiffCounts

	prev := make(map[string]pkgscanner.ProjectResult, len(previous.Projects))
	for _, p := range previous.Projects {
		prev[p.Name] = p
	}

	for _, p := range current.Projects {
		old, ok := prev[p.Name]
		if !ok {
			counts.newResources += len(p.Resources)
			counts.newIssues += countIssues(p)
			continue
		}

		newRes, changedRes := countResourceDiff(p, old)
		counts.newResources += newRes
		counts.changedResources += changedRes

		newIss, existingIss := countIssueDiff(p, old)
		counts.newIssues += newIss
		counts.existingIssues += existingIss
	}

	return counts
}

func countResourceDiff(current, previous pkgscanner.ProjectResult) (newResources, changedResources int) {
	prevChecksums := make(map[string]string, len(previous.Resources))
	for _, r := range previous.Resources {
		prevChecksums[r.Name] = r.Metadata.GetDeepChecksum()
	}

	for _, r := range current.Resources {
		oldChecksum, ok := prevChecksums[r.Name]
		if !ok {
			newResources++
			continue
		}
		if r.Metadata.GetDeepChecksum() != "" && oldChecksum != "" && r.Metadata.GetDeepChecksum() != oldChecksum {
			changedResources++
		}
	}

	return newResources, changedResources
}

func countIssueDiff(current, previous pkgscanner.ProjectResult) (newIssues, existingIssues int) {
	prevIssues := make(map[string]struct{})

	for _, r := range previous.FinopsResults {
		for _, fr := range r.FailingResources {
			prevIssues[r.PolicySlug+"\x00"+fr.CauseAddress] = struct{}{}
		}
	}
	for _, r := range previous.TagPolicyResults {
		for _, fr := range r.FailingResources {
			prevIssues[r.TagPolicyID+"\x00"+fr.Address] = struct{}{}
		}
	}

	for _, r := range current.FinopsResults {
		for _, fr := range r.FailingResources {
			key := r.PolicySlug + "\x00" + fr.CauseAddress
			if _, ok := prevIssues[key]; ok {
				existingIssues++
			} else {
				newIssues++
			}
		}
	}
	for _, r := range current.TagPolicyResults {
		for _, fr := range r.FailingResources {
			key := r.TagPolicyID + "\x00" + fr.Address
			if _, ok := prevIssues[key]; ok {
				existingIssues++
			} else {
				newIssues++
			}
		}
	}

	return newIssues, existingIssues
}

func countIssues(p pkgscanner.ProjectResult) int {
	var total int
	for _, r := range p.FinopsResults {
		total += len(r.FailingResources)
	}
	for _, r := range p.TagPolicyResults {
		total += len(r.FailingResources)
	}
	return total
}

func trackFinopsDiff(ctx context.Context, tracker analytics.AnalyticsClient, runParams *config.ParsedRunParameters, p *pkgscanner.ProjectResult, other []*provider.FinopsPolicyResult) {
	current := make(map[string]map[string]struct{})
	for _, r := range p.FinopsResults {
		addrs := make(map[string]struct{}, len(r.FailingResources))
		for _, fr := range r.FailingResources {
			addrs[fr.CauseAddress] = struct{}{}
		}
		current[r.PolicySlug] = addrs
	}

	source := analytics.CloudIssueFixedSource_Ci
	for _, prev := range other {
		for _, fr := range prev.FailingResources {
			if cur, ok := current[prev.PolicySlug]; ok {
				if _, still := cur[fr.CauseAddress]; still {
					continue
				}
			}
			_ = analytics.TrackCloudIssueFixed(ctx, tracker, analytics.CloudIssueFixedProperties{
				OrgId:           runParams.OrganizationID,
				PolicyId:        prev.PolicyId,
				PolicySlug:      &prev.PolicySlug,
				Type:            analytics.CloudIssueFixedType_FinopsPolicy,
				RepoId:          runParams.RepositoryID,
				ProjectName:     p.Name,
				ResourceAddress: fr.CauseAddress,
				Source:          &source,
			})
		}
	}
}

func trackTaggingDiff(ctx context.Context, tracker analytics.AnalyticsClient, runParams *config.ParsedRunParameters, p *pkgscanner.ProjectResult, other []goprotoevent.TaggingPolicyResult) {
	current := make(map[string]map[string]struct{})
	for _, r := range p.TagPolicyResults {
		addrs := make(map[string]struct{}, len(r.FailingResources))
		for _, fr := range r.FailingResources {
			addrs[fr.Address] = struct{}{}
		}
		current[r.TagPolicyID] = addrs
	}

	source := analytics.CloudIssueFixedSource_Ci
	for _, prev := range other {
		for _, fr := range prev.FailingResources {
			if cur, ok := current[prev.TagPolicyID]; ok {
				if _, still := cur[fr.Address]; still {
					continue
				}
			}
			_ = analytics.TrackCloudIssueFixed(ctx, tracker, analytics.CloudIssueFixedProperties{
				OrgId:           runParams.OrganizationID,
				PolicyId:        prev.TagPolicyID,
				Type:            analytics.CloudIssueFixedType_TagPolicy,
				RepoId:          runParams.RepositoryID,
				ProjectName:     p.Name,
				ResourceAddress: fr.Address,
				Source:          &source,
			})
		}
	}
}

func countsAsAny(counts map[string]int) map[string]any {
	if counts == nil {
		return nil
	}
	converted := make(map[string]any, len(counts))
	for name, count := range counts {
		converted[name] = count
	}
	return converted
}
