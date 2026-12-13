export default {
  expo: {
    name: "Esteira",
    slug: "esteira",
    version: "0.1.0",
    orientation: "default",
    scheme: "esteira",
    icon: "./assets/icon.png",
    userInterfaceStyle: "automatic",
    platforms: ["android", "ios"],
    splash: {
      image: "./assets/icon.png",
      resizeMode: "contain",
      backgroundColor: "#04070a",
    },
    plugins: [
      [
        "expo-camera",
        {
          cameraPermission: "A câmera lê o QR Code de pareamento v2 com o servidor Esteira.",
          microphonePermission: false,
          recordAudioAndroid: false,
        },
      ],
      "expo-secure-store",
    ],
    ios: {
      supportsTablet: true,
      bundleIdentifier: "org.selfstream.esteira",
    },
    android: {
      package: "org.selfstream.esteira",
      edgeToEdgeEnabled: true,
      adaptiveIcon: {
        foregroundImage: "./assets/icon.png",
        backgroundColor: "#04070a",
      },
      blockedPermissions: ["android.permission.RECORD_AUDIO"],
      intentFilters: [
        {
          action: "VIEW",
          data: [{ scheme: "esteira", host: "pair" }],
          category: ["BROWSABLE", "DEFAULT"],
        },
      ],
    },
    extra: {
      repositoryUrl: "https://github.com/BarretoDiego/esteira",
      license: "GNU AGPL-3.0-or-later",
    },
  },
};
