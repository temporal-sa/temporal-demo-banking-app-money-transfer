plugins {
    // Downloads JDK 27 for the build when this machine has an older JDK.
    id("org.gradle.toolchains.foojay-resolver-convention") version "1.0.0"
}

rootProject.name = "banking-worker"
