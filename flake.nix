{
  description = "beamplay: a video player with a rolling CRT beam for HDR OLED displays";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      each = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in {
      packages = each (pkgs: rec {
        beamplay = pkgs.callPackage ./nix/package.nix { };
        default = beamplay;
      });
      devShells = each (pkgs: {
        default = pkgs.mkShell {
          inputsFrom = [ self.packages.${pkgs.stdenv.hostPlatform.system}.beamplay ];
          packages = with pkgs; [ clang-tools wayland-utils ];
        };
      });
    };
}
