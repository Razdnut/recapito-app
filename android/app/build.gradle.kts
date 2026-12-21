plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "dev.recapito.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "dev.recapito.app"
        minSdk = 26
        targetSdk = 35
        // Releases pass both from their tag (scripts/release-version.sh); the
        // fallbacks only name local builds.
        versionCode = providers.gradleProperty("recapito.versionCode").map(String::toInt).getOrElse(1)
        versionName = providers.gradleProperty("recapito.versionName").getOrElse("0.1.0")
    }

    // The upload key reaches the build only through these variables, set by the
    // Release workflow from repository secrets. Without them assembleRelease
    // still works and writes app-release-unsigned.apk.
    val keystore = providers.environmentVariable("RECAPITO_ANDROID_KEYSTORE").orNull
    if (keystore != null) {
        fun required(name: String): String = providers.environmentVariable(name).orNull
            ?: throw GradleException("$name must be set with RECAPITO_ANDROID_KEYSTORE")
        signingConfigs {
            create("release") {
                storeFile = file(keystore)
                storePassword = required("RECAPITO_ANDROID_KEYSTORE_PASSWORD")
                keyAlias = required("RECAPITO_ANDROID_KEY_ALIAS")
                keyPassword = required("RECAPITO_ANDROID_KEY_PASSWORD")
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("release")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_21
        targetCompatibility = JavaVersion.VERSION_21
    }

    kotlinOptions {
        jvmTarget = "21"
    }

    buildFeatures {
        compose = true
    }
}

dependencies {
    val composeBom = platform("androidx.compose:compose-bom:2024.12.01")
    implementation(composeBom)
    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.activity:activity-compose:1.9.3")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.material3:material3")

    testImplementation("junit:junit:4.13.2")
}
