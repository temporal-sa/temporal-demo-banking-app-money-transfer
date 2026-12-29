plugins {
    java
    application
}

application {
    mainClass.set("banking.BankingWorker")
    applicationName = "worker"
    // gRPC's Netty loads a native library. Since JDK 24 the JVM warns about this
    // unless native access is granted. protobuf-java, which the Temporal SDK
    // uses, calls sun.misc.Unsafe memory methods, which the JVM also warns about
    // unless they are allowed.
    applicationDefaultJvmArgs = listOf(
        "--enable-native-access=ALL-UNNAMED",
        "--sun-misc-unsafe-memory-access=allow",
    )
}

repositories {
    mavenCentral()
}

dependencies {
    implementation("io.temporal:temporal-sdk:1.42.0")
    implementation("io.temporal:temporal-envconfig:1.42.0")
    implementation("org.slf4j:slf4j-simple:2.0.20")

    testImplementation("io.temporal:temporal-testing:1.42.0")
    testImplementation(platform("org.junit:junit-bom:6.1.3"))
    testImplementation("org.junit.jupiter:junit-jupiter")
    testImplementation("org.junit.jupiter:junit-jupiter-params")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")
}

tasks.test {
    useJUnitPlatform()
}

java {
    toolchain {
        languageVersion.set(JavaLanguageVersion.of(27))
    }
}
