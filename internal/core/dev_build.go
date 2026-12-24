// Which program may open which database: a development build never opens a database a published version has
// welcomed, so that a program under work cannot migrate the base of a real installation.
package core

// DemoSettingKey is the setting that marks a trial database (`visum demo`).
const DemoSettingKey = "demo"

// DevBuildOpenEnv is the environment variable that lets a development build open such a database anyway.
const DevBuildOpenEnv = "VISUM_DEV_BUILD_OPEN"

// sourceVersion is the version of a plain source build (cmd/visum, var version).
const sourceVersion = "0.0.0-dev"

// IsDevelopmentBuild reports a program that carries no published version: a plain source build, or a container
// image built without its VERSION argument.
func IsDevelopmentBuild(version string) bool {
	v := NormalizeVersion(version)
	return v == "" || v == "dev" || v == sourceVersion
}

// isPublishedVersion reports a recorded version that only a published program can have written.
func isPublishedVersion(version string) bool {
	_, ok := VersionKeyOf(version)
	return ok && !IsDevelopmentBuild(version)
}

// DevBuildRefused decides whether program must leave a database alone, from the last version welcomed on it
// and from its trial mark.
func DevBuildRefused(program, welcomed string, trial bool) bool {
	return IsDevelopmentBuild(program) && isPublishedVersion(welcomed) && !trial
}
