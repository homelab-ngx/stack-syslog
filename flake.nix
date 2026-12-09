{
  description = "A syslog receiver for a homelab-ngx host that stores messages in the journal, as a stack";

  # Only the package, checks and dev shell below use it: the homelab daemon
  # builds the stack with the nixpkgs chosen for it (homelab-stack.json
  # recommends one), and makes this input follow that.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs, ... }:
    let
      rev = self.shortRev or self.dirtyShortRev or "dirty";
      pkgs = nixpkgs.legacyPackages.x86_64-linux;

      # The stack on a stand-in for the daemon's base module, to check that
      # it evaluates. `homelab stacks build .` builds it on the real one.
      system = nixpkgs.lib.nixosSystem {
        system = "x86_64-linux";
        modules = [
          self.nixosModules.default
          {
            boot.isContainer = true;
            networking.hostName = "syslog";
            networking.useNetworkd = true;
            networking.useDHCP = false;
            networking.useHostResolvConf = false;
            services.resolved.enable = true;
            system.stateVersion = "26.11";
          }
        ];
      };
    in
    {
      # What the daemon builds, on its base module (manifest version 8).
      nixosModules.default =
        { pkgs, ... }:
        {
          imports = [ ./stack.nix ];
          nixpkgs.overlays = [
            (final: _: { homelab-syslog = final.callPackage ./package.nix { inherit rev; }; })
          ];
          _module.args.syslog-relay = pkgs.homelab-syslog;
        };

      packages.x86_64-linux = rec {
        homelab-syslog = pkgs.callPackage ./package.nix { inherit rev; };
        default = homelab-syslog;
      };

      checks.x86_64-linux = {
        inherit (self.packages.x86_64-linux) homelab-syslog;
        # Evaluates the whole system without building it.
        stack = pkgs.runCommand "stack-eval" { } ''
          echo ${builtins.unsafeDiscardStringContext system.config.system.build.toplevel.drvPath} > $out
        '';
      };

      devShells.x86_64-linux.default = pkgs.mkShell {
        packages = with pkgs; [
          go
          gopls
        ];
      };
    };
}
