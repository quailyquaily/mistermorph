// A test entry for tests/profile-image-fallbacks.test.tsx and tests/web/profile-image-fallbacks.test.tsx: the
// profile images that are not contacts' (an agent's, the upload field's in the page and in its dialog, a
// contributor's, an agent on the overview), each with the same image, changed in place. No network.
import type { CanvasRenderingContext2D } from "nsh";
import { mount, signal, Text, token, View } from "nsh";
import { Button } from "nsh/base";
import { AgentProfileImage } from "../../components/frame/AgentSwitcher";
import { CreditProfileImage } from "../../components/settings/CoContributors";
import { ImageUploadField } from "../../components/settings/ImageUploadField";
import { CutoutProfileImage } from "../../components/shared/CutoutProfileImage";
import { createImageUse } from "../../components/shared/usableImage";
import { THEMES } from "../../lib/core/themes.js";
import { themeState } from "../../lib/stores/index.js";
import { DEFAULT_PROFILE_IMAGE_MARKUP } from "../../pages/setup/default-profile-image";
import logo from "../../assets/images/app_logo_current.svg";
import { IMAGES } from "./profile-images";

const image = signal("");
// GitHub's pictures come from the network: only the headless tests, which load none, give it a link.
const link = signal("");

/** The overview's: what it paints is told by its name (a canvas cannot be read). */
function Portrait() {
  const use = createImageUse(() => image());
  const paint = (cx: CanvasRenderingContext2D, size: number) => {
    cx.fillStyle = String(token("blue"));
    cx.fillRect(size / 4, size / 4, size / 2, size / 2);
  };
  return (
    <CutoutProfileImage
      size={64}
      image={use}
      paint={paint}
      background={String(token("card"))}
      notch={{ x: 51, y: 49, w: 13, h: 13, radius: 3 }}
      testID={`portrait.${use.usable() ? "image" : "default"}`}
    />
  );
}

mount(() => (
  <View class="flex-1 gap-3 bg-background p-3" testID="ground">
    <View class="flex-row flex-wrap gap-2">
      <Each of={THEMES} key={(theme) => theme.id}>
        {(theme) => (
          <Button testID={`theme-${theme().id}`} onPress={() => themeState.setTheme(theme().id)}>
            <Text class="text-foreground">{theme().name}</Text>
          </Button>
        )}
      </Each>
      <Each of={Object.keys(IMAGES)} key={(id) => id}>
        {(id) => (
          <Button testID={`image-${id()}`} onPress={() => image.set(IMAGES[id()])}>
            <Text class="text-foreground">{id()}</Text>
          </Button>
        )}
      </Each>
      <Each of={["someone", "another"]} key={(id) => id}>
        {(id) => (
          <Button testID={`link-${id()}`} onPress={() => link.set(`https://github.com/${id()}`)}>
            <Text class="text-foreground">{id()}</Text>
          </Button>
        )}
      </Each>
    </View>
    <View class="flex-row items-center gap-3">
      <AgentProfileImage image={image()} size={24} testID="agent" />
      <AgentProfileImage image={image()} size={64} testID="agent-large" />
      <AgentProfileImage image={image()} size={24} dim testID="agent-dim" />
      <CreditProfileImage id="p" name="Ada Lovelace" link={link()} testID="credit" />
      <Portrait />
    </View>
    <View class="flex-row items-start gap-3">
      <ImageUploadField previewUrl={image()} defaultImage={logo} testID="upload-logo" />
      <ImageUploadField previewUrl={image()} defaultMarkup={DEFAULT_PROFILE_IMAGE_MARKUP} testID="upload-markup" />
      <ImageUploadField previewUrl={image()} testID="upload-cube" />
    </View>
  </View>
));
