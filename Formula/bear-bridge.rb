class BearBridge < Formula
  desc "Put your Bear notes online for your AI agents, behind a login and with undo"
  homepage "https://github.com/TobiasPrt/bear-cloud-mcp"
  url "https://github.com/TobiasPrt/bear-cloud-mcp.git", tag: "v0.1.0"
  license "MIT"
  head "https://github.com/TobiasPrt/bear-cloud-mcp.git", branch: "main"

  depends_on "go" => :build
  depends_on "cloudflared"
  depends_on :macos

  def install
    system "go", "build", *std_go_args(ldflags: "-X main.version=#{version}"), "./cmd/bear-bridge"
  end

  def caveats
    <<~EOS
      First time:       bear-bridge setup
      After an update:  bear-bridge restart
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/bear-bridge version")
    assert_match "bear-bridge setup", shell_output("#{bin}/bear-bridge --dir #{testpath} doctor", 1)
  end
end
