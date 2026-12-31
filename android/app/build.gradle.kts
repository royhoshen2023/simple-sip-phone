import java.util.Properties

plugins {
  alias(libs.plugins.android.application)
  alias(libs.plugins.compose.compiler)
}

// Release signing (the Play upload key): from android/upload.properties on your computer, or from the
// environment in CI. Neither is in the repository. Without them the release build is left unsigned.
val upload = Properties().apply {
  val file = rootProject.file("upload.properties")
  if (file.exists()) file.inputStream().use { load(it) }
}
fun uploadValue(name: String): String? = upload.getProperty(name) ?: System.getenv("SIPPHONE_UPLOAD_${name.uppercase()}")

android {
  namespace = "com.royhoshen2023.sipphone"
  compileSdk {
    version = release(37) { minorApiLevel = 2 }
  }
  defaultConfig {
    applicationId = "com.royhoshen2023.sipphone"
    minSdk = 28
    targetSdk = 36
    versionCode = 1
    versionName = "0.1.0-dev"
    manifestPlaceholders["appLabel"] = "SipPhone"
    // Phones from the last ten years; leaves out the emulator-only x86 builds of linphone.
    ndk { abiFilters += listOf("arm64-v8a", "armeabi-v7a") }
  }

  signingConfigs {
    // A fixed debug key, so a newer test build installs over an older one wherever it was built.
    // It is public: it signs only the test app (com.royhoshen2023.sipphone.dev), never the Play app.
    getByName("debug") {
      storeFile = file("debug.keystore")
      storePassword = "android"
      keyAlias = "androiddebugkey"
      keyPassword = "android"
    }
    create("upload") {
      uploadValue("storeFile")?.let { storeFile = rootProject.file(it) }
      storePassword = uploadValue("storePassword")
      keyAlias = uploadValue("keyAlias")
      keyPassword = uploadValue("keyPassword")
    }
  }

  buildTypes {
    debug {
      // Its own app next to the Play one, named "SipPhone Dev".
      applicationIdSuffix = ".dev"
      versionNameSuffix = "+debug"
      manifestPlaceholders["appLabel"] = "SipPhone Dev"
    }
    release {
      isMinifyEnabled = true
      isShrinkResources = true
      proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
      if (uploadValue("storeFile") != null) signingConfig = signingConfigs.getByName("upload")
    }
  }
  compileOptions {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
  }
  buildFeatures {
    compose = true
    buildConfig = true
  }
  testOptions {
    unitTests.isReturnDefaultValues = true
  }
  packaging {
    resources { excludes += "/META-INF/{AL2.0,LGPL2.1}" }
    // Compressed in the APK: a test build to download is about half the size. Android unpacks them on install.
    jniLibs { useLegacyPackaging = true }
    dex { useLegacyPackaging = true }
  }
}

kotlin {
  jvmToolchain(21)
}

dependencies {
  implementation(libs.linphone)
  implementation(libs.androidx.core.ktx)
  implementation(libs.androidx.core.telecom)
  implementation(libs.androidx.activity.compose)
  implementation(libs.androidx.lifecycle.runtime.compose)
  implementation(libs.androidx.lifecycle.process)
  // linphone plays the phone's own ringtone only with this library present.
  implementation(libs.androidx.media)
  implementation(libs.kotlinx.coroutines.android)

  implementation(platform(libs.androidx.compose.bom))
  implementation(libs.androidx.compose.ui)
  implementation(libs.androidx.compose.ui.tooling.preview)
  implementation(libs.androidx.compose.material3)
  // The few extra icons the call screen uses are copied into ui/icons instead of the whole icon library.
  implementation(libs.androidx.compose.material.icons.core)
  debugImplementation(libs.androidx.compose.ui.tooling)

  testImplementation(libs.junit)
}
