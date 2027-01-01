# The player, its library window and presets. The library finds the player and
# the presets beside itself, so the whole folder is installed together.
{ lib, buildGoModule, pkg-config, makeWrapper, qt6, kdePackages, python3
, ffmpeg, libplacebo, sdl3, vulkan-headers, vulkan-loader, wayland, libdrm
, systemd, libinput, seatd, libass, fontconfig, xdg-utils, util-linux }:

let
  python = python3.withPackages (p: [ p.pyside6 p.shiboken6 p.jeepney ]);
in
buildGoModule {
  pname = "beamplay";
  version = "0-unstable";
  src = lib.cleanSource ../.;
  modRoot = "beamplay";
  subPackages = [ "cmd/beamplay" ];
  vendorHash = "sha256-d9vP44eI8fCL9RWMbq3jjrCxRxRwj7BING3nUK0DEf0=";

  # The step that fetches the Go modules has no Qt, which this hook insists on.
  overrideModAttrs = old: {
    nativeBuildInputs = builtins.filter (x: x != qt6.wrapQtAppsHook) old.nativeBuildInputs;
  };
  nativeBuildInputs = [ pkg-config makeWrapper qt6.wrapQtAppsHook ];
  buildInputs = [
    ffmpeg libplacebo sdl3 vulkan-headers vulkan-loader wayland libdrm systemd
    libinput seatd libass fontconfig qt6.qtbase qt6.qtdeclarative qt6.qtwayland
    kdePackages.kirigami kdePackages.qqc2-desktop-style kdePackages.layer-shell-qt
  ];
  # The test suite needs a GPU, fixtures and a display server.
  doCheck = false;

  postInstall = ''
    app=$out/share/beamplay/beamplay
    mkdir -p $app
    cp -r presets shaders ui scripts system config.example.toml $app/
    cp -r ../LICENSE ../THIRD-PARTY.md ../LICENSES "$app/../"
    # The Go runtime and both modules carry the same Go Authors notice.
    # go mod vendor omits the separate font notice in gofont/ttfs/README.
    cmp vendor/golang.org/x/{image,text}/LICENSE
    cp vendor/golang.org/x/image/LICENSE "$app/../LICENSES/Go-x-image-x-text.txt"
    cp ../nix/Go-font.txt "$app/../LICENSES/Go-font.txt"

    # The store is read-only. Expand the viewer's state directory at run time.
    for script in "$app/scripts/kms-play.sh" "$app/scripts/kms-list.sh"; do
      substituteInPlace "$script" --replace-fail '$root/logs' \
        "\''${XDG_STATE_HOME:-\$HOME/.local/state}/beamplay/logs"
      sh -n "$script"
    done
    mv $out/bin/beamplay $app/beamplay
    ln -s $app/beamplay $out/bin/beamplay
    makeWrapper ${python}/bin/python3 $out/bin/beamplay-ui \
      --add-flags "-m beamplay_ui" --set PYTHONPATH $app/ui \
      --prefix PATH : ${lib.makeBinPath [ ffmpeg kdePackages.libkscreen xdg-utils util-linux ]}
  '';

  meta = {
    description = "Video player with a rolling CRT beam for high-refresh HDR OLED displays";
    license = lib.licenses.gpl3Plus;
    platforms = lib.platforms.linux;
    mainProgram = "beamplay-ui";
  };
}
