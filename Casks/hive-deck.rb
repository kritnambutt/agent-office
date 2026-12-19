# Homebrew cask for the Hive Deck desktop app. This repository is its own tap:
#
#   brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck
#   brew install --cask kritnambutt/hive-deck/hive-deck
#
# The release workflow sets version and sha256 after each desktop release (scripts/update-cask.sh).
cask "hive-deck" do
  arch arm: "arm64", intel: "amd64"

  version "0.0.12"
  sha256 arm:   "c6278e47347d1d18c648275ff9206e3a6d1aa6a0068b4150e01c3cad31cc51fb",
         intel: "9900703b2537bb1c233a06f321d007d87179b0573c140eb0f44764d9cc228833"

  url "https://github.com/kritnambutt/hive-deck/releases/download/v#{version}/hive-deck-desktop-darwin-#{arch}.zip"
  name "Hive Deck"
  desc "Desktop harness for commanding coding agents, with a live 3D office"
  homepage "https://github.com/kritnambutt/hive-deck"

  livecheck do
    url :url
    strategy :github_latest
  end

  # The app updates itself from GitHub releases.
  auto_updates true
  depends_on macos: ">= :big_sur"

  app "Hive Deck.app"

  # The app is ad-hoc signed, not notarized: without this macOS refuses to open it
  # ("Apple could not verify…"), because Homebrew marks what it downloads as quarantined.
  postflight do
    system_command "/usr/bin/xattr",
                   args:         ["-dr", "com.apple.quarantine", "#{appdir}/Hive Deck.app"],
                   must_succeed: false
  end

  zap trash: [
    "~/Library/Caches/agent-office/desktop",
    "~/Library/Caches/com.github.kritnambutt.hive-deck",
    "~/Library/Preferences/com.github.kritnambutt.hive-deck.plist",
    "~/Library/Saved Application State/com.github.kritnambutt.hive-deck.savedState",
  ]

  caveats <<~EOS
    If macOS still says it can't verify Hive Deck, run:
      xattr -dr com.apple.quarantine "#{appdir}/Hive Deck.app"
  EOS
end
