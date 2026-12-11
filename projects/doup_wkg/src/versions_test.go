package src

import (
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
)

func TestSelectsTheHighestMatchingVersionThatIsNotYanked(t *testing.T) {
	info := func(version string, yanked bool) versionInfo {
		return versionInfo{version: semver.MustParse(version), yanked: yanked}
	}
	versions := []versionInfo{
		info("0.1.0", false), info("0.1.2", true), info("0.1.1", false), info("0.2.0", false), info("0.3.0-rc.1", false),
	}
	selected := func(requirement string) string {
		constraints, err := semver.NewConstraint(requirement)
		if err != nil {
			t.Fatal(err)
		}
		if version := selectVersion(versions, constraints); version != nil {
			return version.String()
		}
		return ""
	}
	assert.Equal(t, "0.1.1", selected("^0.1.0"))
	assert.Equal(t, "0.1.1", selected("~0.1"))
	assert.Equal(t, "0.2.0", selected("*"))
	assert.Equal(t, "0.3.0-rc.1", selected(">=0.3.0-0"))
	assert.Empty(t, selected("=0.1.2"))
	assert.Empty(t, selected("^1"))
	assert.Equal(t, "0.2.0", selectVersion(versions, nil).String(), "nil is any version but pre-releases")

	assert.Equal(t, []string{"0.1.0", "0.1.1", "0.2.0", "0.3.0-rc.1"}, availableVersions(versions))
	assert.Empty(t, availableVersions(nil))
}
