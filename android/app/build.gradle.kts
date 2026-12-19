import java.util.Properties

plugins { id("com.android.application") }

android {
    namespace = "com.godcli.android"
    compileSdk { version = release(36) { minorApiLevel = 1 } }
    defaultConfig {
        applicationId = "com.godcli.android"
        minSdk = 26
        targetSdk = 36
        // Raise both with every change to the app: the phones update only to a higher code.
        versionCode = 2
        versionName = "1.1"
        // Another address only to try an update; always https, or a phone could be handed someone else's app list.
        val updateUrl = providers.gradleProperty("updateUrl").getOrElse("https://github.com/giorgiomanieri/GodCLI/releases/latest/download")
        require(updateUrl.startsWith("https://")) { "updateUrl must be an https address." }
        buildConfigField("String", "UPDATE_URL", "\"$updateUrl\"")
    }
    androidResources { localeFilters += listOf("en", "it", "fr", "es", "de") }
    buildFeatures { buildConfig = true }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    // Only scripts/build-android.mjs signs: the key is not in the repository.
    val signingFile = providers.gradleProperty("signingFile").orNull
    if (signingFile != null) {
        val signing = Properties().apply { file(signingFile).inputStream().use(::load) }
        signingConfigs.create("release") {
            storeFile = file(signing.getProperty("storeFile"))
            storePassword = signing.getProperty("storePassword")
            keyAlias = signing.getProperty("keyAlias")
            keyPassword = signing.getProperty("keyPassword")
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("release")
        }
    }
}

// The connector asks for the server edition of the library, which clashes with Android's.
configurations.configureEach {
    val tink = "com.google.crypto.tink:tink-android:1.20.0"
    resolutionStrategy {
        force(tink)
        dependencySubstitution { substitute(module("com.google.crypto.tink:tink")).using(module(tink)) }
    }
}

dependencies {
    implementation("androidx.fragment:fragment:1.8.9")
    // Lets the page hand a file it made to the app, for the paired address only.
    implementation("androidx.webkit:webkit:1.14.0")
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
    // Web Push through Google, with no Firebase project of our own.
    implementation("org.unifiedpush.android:connector:3.3.6")
    implementation("org.unifiedpush.android:embedded-fcm-distributor:3.1.0")
    testImplementation("junit:junit:4.13.2")
    // Android's own JSON classes are empty in local tests.
    testImplementation("org.json:json:20250517")
}
