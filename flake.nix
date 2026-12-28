{
  description = "vega: a local music player built on ggui and ggau";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    ggui = {
      url = "github:ironpark/ggui";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      ggui,
    }:
    let
      inherit (nixpkgs) lib;

      forAllSystems =
        f:
        lib.genAttrs [
          "x86_64-linux"
          "aarch64-linux"
          "aarch64-darwin"
        ] (system: f nixpkgs.legacyPackages.${system});

      # A ggui app is Go without cgo: what it needs of the system it opens at
      # run time through purego, by name. Nix has no global library path for
      # those names to resolve in, so the Linux ones are listed here.
      runtimeLibraries =
        pkgs:
        lib.optionals pkgs.stdenv.hostPlatform.isLinux (
          with pkgs;
          [
            # The window: Wayland or X11, drawn with Vulkan or OpenGL.
            libGL
            vulkan-loader
            wayland
            libxkbcommon
            libx11
            libxcursor
            libxext
            libxi
            libxinerama
            libxrandr
            libxrender
            # The sound, where no PulseAudio or PipeWire answers.
            alsa-lib
          ]
        );
    in
    {
      devShells = forAllSystems (pkgs: rec {
        default = pkgs.mkShell {
          packages = with pkgs; [
            # The version go.mod names; nixpkgs-unstable follows Go's releases.
            go
            gopls
            # staticcheck.
            go-tools
            # `ggui dev`, `ggui build`, `ggui doctor`.
            ggui.packages.${pkgs.stdenv.hostPlatform.system}.default
            # The tests make their music files with it.
            ffmpeg-headless
            # The MPRIS test starts a bus of its own.
            dbus
          ];

          env.CGO_ENABLED = 0;

          # The binaries go builds have no run path, so the shell lends them
          # the libraries.
          LD_LIBRARY_PATH = lib.makeLibraryPath (runtimeLibraries pkgs);
        };

        # The default shell for a machine with no display and no GPU: Mesa
        # draws in software into a surfaceless EGL context, which is all the
        # render tests (ggui's dev/uitest) need. `nix develop .#headless`.
        #
        # Listing Mesa here does not keep it from the garbage collector: a
        # shell entered without a profile roots nothing. Give it one, as
        # direnv does for the default shell:
        #   nix develop --profile .direnv/headless-profile .#headless
        headless = default.overrideAttrs (old: {
          # fc-match, which ggui asks for the system's fonts.
          nativeBuildInputs = old.nativeBuildInputs ++ [ pkgs.fontconfig ];
          LD_LIBRARY_PATH = old.LD_LIBRARY_PATH + ":" + lib.makeLibraryPath [ pkgs.mesa ];
          __EGL_VENDOR_LIBRARY_DIRS = "${pkgs.mesa}/share/glvnd/egl_vendor.d";
          LIBGL_ALWAYS_SOFTWARE = "1";
          EGL_PLATFORM = "surfaceless";
          # Fonts for the pictures: this machine may have none with Hangul.
          FONTCONFIG_FILE = pkgs.makeFontsConf {
            fontDirectories = [
              # Sans and monospaced, each with bold and italic.
              pkgs.dejavu_fonts
              pkgs.noto-fonts
              pkgs.noto-fonts-cjk-sans
              pkgs.noto-fonts-color-emoji
            ];
          };
        });
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
