// Which program may open which database: a development build never opens a database a published version has
// welcomed, so that a program under work cannot migrate the base of a real installation.
package core

const DemoSettingKey = "demo"

// DevBuildOpenEnv is the environment variable that lets a development build open such a database anyway.
const DevBuildOpenEnv = "VISUM_DEV_BUILD_OPEN"

const sourceVersion = "0.0.0-dev"

// A container image built without its VERSION argument is a development build too.
func IsDevelopmentBuild(version string) bool {
	v := NormalizeVersion(version)
	return v == "" || v == "dev" || v == sourceVersion
}

// isPublishedVersion reports a recorded version that only a published program can have written.
func isPublishedVersion(version string) bool {
	_, ok := VersionKeyOf(version)
	return ok && !IsDevelopmentBuild(version)
}

func DevBuildRefused(program, welcomed string, trial bool) bool {
	return IsDevelopmentBuild(program) && isPublishedVersion(welcomed) && !trial
}
