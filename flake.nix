{
  description = "SekaiLab MC - Cross-platform Minecraft Java & Bedrock server manager";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      supportedSystems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs supportedSystems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs:
        let
          version = "0.1.0";

          frontend = pkgs.buildNpmPackage {
            pname = "sekailab-mc-frontend";
            inherit version;
            src = ./frontend;
            nodejs = pkgs.nodejs_22;

            npmDepsHash = "sha256-fQRdLw059VqMt+e6O1gfyvNqDKd2HyApmccvQBHFPp8=";

            installPhase = ''
              runHook preInstall
              mkdir -p $out
              cp -r ../web/dist/* $out/
              runHook postInstall
            '';
          };

          commonMeta = with pkgs.lib; {
            description = "Cross-platform Minecraft Java & Bedrock local server manager";
            homepage = "https://github.com/mkkurisu/SekaiLab_MC";
            license = licenses.gpl3Only;
            platforms = [ "x86_64-linux" "aarch64-linux" ];
          };

          vendorHash = "sha256-h3y9CejFWRvxWmOVACsHrDv2oLx7Ho7jBx+OrIjTnN0=";

          desktopItem = pkgs.makeDesktopItem {
            name = "sekailab-mc";
            desktopName = "SekaiLab MC";
            comment = "Cross-platform Minecraft Java & Bedrock local server manager";
            exec = "sekailab-mc";
            icon = "sekailab-mc";
            terminal = false;
            categories = [ "Game" "Utility" ];
            startupWMClass = "SekaiLab MC";
          };

          javaPath = pkgs.lib.makeBinPath [ pkgs.jdk25_headless ];
        in
        {
          sekailab-mc = pkgs.buildGoModule {
            pname = "sekailab-mc";
            inherit version vendorHash;
            src = ./.;

            subPackages = [ "." ];
            tags = [ "webkit2_41" "production" ];
            ldflags = [ "-s" "-w" ];

            nativeBuildInputs = with pkgs; [
              pkg-config
              wrapGAppsHook3
              copyDesktopItems
            ];

            buildInputs = with pkgs; [
              gtk3
              webkitgtk_4_1
              glib-networking
            ];

            desktopItems = [ desktopItem ];

            preBuild = ''
              rm -rf web/dist
              mkdir -p web/dist
              cp -r ${frontend}/* web/dist/
            '';

            postInstall = ''
              ln -s $out/bin/sekailab-mc $out/bin/SekaiLab-MC
              install -Dm644 build/appicon.png $out/share/icons/hicolor/1024x1024/apps/sekailab-mc.png
              mkdir -p $out/share/pixmaps
              ln -s ../icons/hicolor/1024x1024/apps/sekailab-mc.png $out/share/pixmaps/sekailab-mc.png
            '';

            preFixup = ''
              gappsWrapperArgs+=(
                --suffix PATH : ${javaPath}
              )
            '';

            # Tests may invoke `go build` or network helpers unavailable in the Nix sandbox
            doCheck = false;

            meta = commonMeta // {
              mainProgram = "sekailab-mc";
            };
          };

          sekailab-daemon = pkgs.buildGoModule {
            pname = "sekailab-daemon";
            inherit version vendorHash;
            src = ./.;

            subPackages = [ "cmd/sekailab-daemon" ];
            env.CGO_ENABLED = 0;
            ldflags = [ "-s" "-w" ];

            nativeBuildInputs = with pkgs; [
              makeWrapper
            ];

            preBuild = ''
              rm -rf web/dist
              mkdir -p web/dist
              cp -r ${frontend}/* web/dist/
            '';

            postInstall = ''
              wrapProgram $out/bin/sekailab-daemon \
                --suffix PATH : ${javaPath}
            '';

            doCheck = false;

            meta = commonMeta // {
              mainProgram = "sekailab-daemon";
            };
          };

          default = self.packages.${pkgs.stdenv.hostPlatform.system}.sekailab-mc;
        }
      );

      apps = forAllSystems (pkgs: {
        default = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.sekailab-mc}/bin/sekailab-mc";
          meta.description = "SekaiLab MC desktop application";
        };
        sekailab-daemon = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.sekailab-daemon}/bin/sekailab-daemon";
          meta.description = "SekaiLab MC headless daemon";
        };
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            nodejs_22
            wails
            pkg-config
            gtk3
            webkitgtk_4_1
            glib-networking
          ];

          shellHook = ''
            export WEBKIT_DISABLE_COMPOSITING_MODE=1
          '';
        };
      });

      overlays.default = final: prev: {
        sekailab-mc = self.packages.${prev.stdenv.hostPlatform.system}.sekailab-mc;
        sekailab-daemon = self.packages.${prev.stdenv.hostPlatform.system}.sekailab-daemon;
      };
    };
}
