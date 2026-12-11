package src

import (
	"slices"

	"github.com/Masterminds/semver/v3"
)

// anyVersion is the requirement of a Package without one, which (as `*` does) excludes pre-releases.
var anyVersion, _ = semver.NewConstraint("*")

// selectVersion is the highest version that isn't yanked & matches requirement, nil if there's none.
func selectVersion(versions []versionInfo, requirement *semver.Constraints) *semver.Version {
	if requirement == nil {
		requirement = anyVersion
	}
	var selected *semver.Version
	for _, info := range versions {
		if info.yanked || !requirement.Check(info.version) {
			continue
		}
		if selected == nil || info.version.GreaterThan(selected) {
			selected = info.version
		}
	}
	return selected
}

// availableVersions is every version that isn't yanked, in ascending order.
func availableVersions(versions []versionInfo) []string {
	var available []*semver.Version
	for _, info := range versions {
		if !info.yanked {
			available = append(available, info.version)
		}
	}
	slices.SortFunc(available, (*semver.Version).Compare)
	names := make([]string, len(available))
	for i, version := range available {
		names[i] = version.String()
	}
	return names
}
