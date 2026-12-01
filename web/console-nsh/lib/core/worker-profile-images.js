// The worker profile image images, one per logo style in WORKER_PROFILE_IMAGE_STYLES. Kept apart from
// worker-identity.js, which stays free of asset imports.
import aojashin from "../../assets/worker-profile-images/aojashin.svg";
import bunko from "../../assets/worker-profile-images/bunko.svg";
import denko from "../../assets/worker-profile-images/denko.svg";
import night from "../../assets/worker-profile-images/night.svg";
import paper from "../../assets/worker-profile-images/paper.svg";
import rinko from "../../assets/worker-profile-images/rinko.svg";
import suimen from "../../assets/worker-profile-images/suimen.svg";

const WORKER_PROFILE_IMAGE_URLS = Object.freeze({ aojashin, bunko, denko, night, paper, rinko, suimen });

export function workerProfileImageURL(style) {
  return WORKER_PROFILE_IMAGE_URLS[style] || WORKER_PROFILE_IMAGE_URLS.aojashin;
}
