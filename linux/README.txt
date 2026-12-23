Dreadnought private server launcher for Linux

Dreadnought is a Windows game, so on Linux it runs through Proton (Steam) or
Wine. This starts the normal launcher inside the same Wine/Proton setup the game
uses; the launcher opens in your web browser (sign-in, game folder, options, Play).

1. Unpack this folder anywhere.
2. Run:  ./dn-launcher-linux.sh
   Optional: ./dn-launcher-linux.sh --install   (adds a menu entry with icon)

It finds Dreadnought in your Steam libraries. If it is installed somewhere
else, tell it where (the folder that contains DreadGame/):
   DN_GAME_DIR="/path/to/Dreadnought" ./dn-launcher-linux.sh

Proton is used when the game already has a Proton prefix (you started
Dreadnought from Steam at least once); otherwise Wine, with its own prefix in
~/.local/share/dreadnought-wine. Force one with DN_RUNNER=proton or
DN_RUNNER=wine. Settings can also go in ~/.config/dreadnought-launcher/config.

Sign out / switch account:  ./dn-launcher-linux.sh --sign-out

Offline mode (bots, when the server cannot be reached)

Choose "Play offline" in the launcher. The first time it offers to download
offline mode (about 17 MB) from the launcher's releases on GitHub, which works
while the game server is down. It goes into a folder "offline" next to
dn-launcher-linux.sh. "Remove offline mode" in the same box takes it away
again; "Send offline logs" there helps with problems.

Everything runs on your PC, inside the same Proton or Wine prefix as the game;
you need no root, service or extra program. The game gets its own settings and
log folder (Saved_Offline). Offline progress is not saved to your account.
To play with your own hangar, answer Yes to "Keep a copy of your save on this
PC for offline play?" or turn it on in Settings while the server can be
reached. A match needs about 1.5 GB of memory besides the game. Logs: in the
prefix, under AppData/Local/DreadnoughtPrivateServer/offline/logs.

Offline mode was tried with Proton/GE-Proton. With a plain distribution Wine it
has not been tried. If your Wine cannot make junctions, the launcher uses links
made with ln, which is also untested there; "Remove offline mode" then leaves
those links behind, and you can delete the offline data folder with your file
manager (that removes the links, not your game).
