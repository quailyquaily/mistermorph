import { defineStore } from "./define-store.js";

import {
  loadEndpoints,
  runtimeApiDownloadForEndpoint,
  runtimeApiFetchForEndpoint,
} from "../core/context";
import { CONSOLE_LOCAL_ENDPOINT_REF } from "../core/endpoints";
import { loadPersonaRecord, PERSONA_PROFILE_IMAGE_ENDPOINT } from "../core/persona-profile";
import { endpointState } from "./endpointStore";

const identityInflightByEndpoint = new Map();
const profileImageInflightByEndpoint = new Map();

function selectedEndpointRef() {
  return String(endpointState.selectedRef || "").trim() || CONSOLE_LOCAL_ENDPOINT_REF;
}

function normalizeEndpointRef(value) {
  return String(value || "").trim() || selectedEndpointRef();
}

function cachedEndpointProfileImageURL(endpointRef) {
  const endpoint = endpointState.items.find(
    (item) => String(item?.endpoint_ref || "").trim() === endpointRef
  );
  return String(endpoint?.profile_image_url || "").trim();
}

function shouldIgnorePersonaLoadError(err) {
  return err?.status === 401 || err?.status === 404;
}

async function fetchPersonaName(endpointRef, options = {}) {
  try {
    const record = await loadPersonaRecord(
      (pathname, fetchOptions) => runtimeApiFetchForEndpoint(endpointRef, pathname, fetchOptions),
      { perfSource: options.perfSource }
    );
    return String(record.profile.name || "").trim();
  } catch (err) {
    if (!shouldIgnorePersonaLoadError(err)) {
      throw err;
    }
    return "";
  }
}

async function fetchPersonaProfileImageBlob(endpointRef, options = {}) {
  try {
    return await runtimeApiDownloadForEndpoint(endpointRef, PERSONA_PROFILE_IMAGE_ENDPOINT, {
      perfSource: options.perfSource,
    });
  } catch (err) {
    if (shouldIgnorePersonaLoadError(err)) {
      return null;
    }
    throw err;
  }
}

const usePersonaStore = defineStore("persona", {
  state: () => ({
    endpointRef: "",
    name: "",
    profileImageURL: "",
    identityLoaded: false,
    profileImageLoaded: false,
    identityLoading: false,
    profileImageLoading: false,
    identityError: "",
    profileImageError: "",
    identitySeq: 0,
    profileImageSeq: 0,
  }),
  actions: {
    /** The session is over: the persona goes, and an answer still on its way is not taken. */
    forget() {
      this.endpointRef = "";
      this.name = "";
      this.identityLoaded = false;
      this.profileImageLoaded = false;
      this.identityError = "";
      this.profileImageError = "";
      this.identitySeq += 1;
      this.profileImageSeq += 1;
      this.setProfileImageURL("");
    },
    setEndpoint(endpointRef) {
      const ref = normalizeEndpointRef(endpointRef);
      if (this.endpointRef === ref) {
        return ref;
      }
      this.endpointRef = ref;
      this.name = "";
      this.identityLoaded = false;
      this.profileImageLoaded = false;
      this.identityError = "";
      this.profileImageError = "";
      this.identitySeq += 1;
      this.profileImageSeq += 1;
      this.setProfileImageURL("");
      return ref;
    },
    setProfileImageURL(nextURL) {
      const current = String(this.profileImageURL || "");
      if (current && current !== nextURL && current.startsWith("blob:")) {
        URL.revokeObjectURL(current);
      }
      this.profileImageURL = nextURL || "";
    },
    async loadIdentity(options = {}) {
      const endpointRef = this.setEndpoint(options.endpointRef);
      if (!options.force && this.identityLoaded && this.endpointRef === endpointRef) {
        return this.name;
      }

      const seq = this.identitySeq + 1;
      this.identitySeq = seq;
      this.identityLoading = true;
      this.identityError = "";
      let promise = null;
      try {
        promise = options.force ? null : identityInflightByEndpoint.get(endpointRef);
        if (!promise) {
          promise = fetchPersonaName(endpointRef, { perfSource: options.perfSource });
          identityInflightByEndpoint.set(endpointRef, promise);
        }
        const name = await promise;
        if (seq !== this.identitySeq || this.endpointRef !== endpointRef) {
          return name;
        }
        this.name = name;
        this.identityLoaded = true;
        this.identityError = "";
        return this.name;
      } catch (err) {
        if (seq === this.identitySeq && this.endpointRef === endpointRef) {
          this.identityError = err?.message || "failed to load persona identity";
        }
        throw err;
      } finally {
        if (identityInflightByEndpoint.get(endpointRef) === promise) {
          identityInflightByEndpoint.delete(endpointRef);
        }
        if (seq === this.identitySeq && this.endpointRef === endpointRef) {
          this.identityLoading = false;
        }
      }
    },
    async loadProfileImage(options = {}) {
      const endpointRef = this.setEndpoint(options.endpointRef);
      if (!options.force && this.profileImageLoaded && this.endpointRef === endpointRef) {
        return this.profileImageURL;
      }

      const previousCachedURL = cachedEndpointProfileImageURL(endpointRef);
      const cachedURL = options.force ? "" : previousCachedURL;
      if (cachedURL) {
        this.setProfileImageURL(cachedURL);
        this.profileImageLoaded = true;
        this.profileImageError = "";
        return this.profileImageURL;
      }

      const seq = this.profileImageSeq + 1;
      this.profileImageSeq = seq;
      this.profileImageLoading = true;
      this.profileImageError = "";
      let promise = null;
      try {
        promise = options.force ? null : profileImageInflightByEndpoint.get(endpointRef);
        if (!promise) {
          promise = fetchPersonaProfileImageBlob(endpointRef, { perfSource: options.perfSource });
          profileImageInflightByEndpoint.set(endpointRef, promise);
        }
        const blob = await promise;
        const nextURL = blob ? URL.createObjectURL(blob) : "";
        if (seq !== this.profileImageSeq || this.endpointRef !== endpointRef) {
          if (nextURL) {
            URL.revokeObjectURL(nextURL);
          }
          return nextURL;
        }
        this.setProfileImageURL(nextURL);
        this.profileImageLoaded = true;
        this.profileImageError = "";
        if (blob || previousCachedURL) {
          await loadEndpoints().catch(() => {});
        }
        return this.profileImageURL;
      } catch (err) {
        if (seq === this.profileImageSeq && this.endpointRef === endpointRef) {
          this.profileImageError = err?.message || "failed to load persona profile image";
        }
        throw err;
      } finally {
        if (profileImageInflightByEndpoint.get(endpointRef) === promise) {
          profileImageInflightByEndpoint.delete(endpointRef);
        }
        if (seq === this.profileImageSeq && this.endpointRef === endpointRef) {
          this.profileImageLoading = false;
        }
      }
    },
    async loadSummary(options = {}) {
      const endpointRef = normalizeEndpointRef(options.endpointRef);
      const [identityResult, profileImageResult] = await Promise.allSettled([
        this.loadIdentity({
          endpointRef,
          force: options.force === true,
          perfSource: options.perfSource,
        }),
        this.loadProfileImage({
          endpointRef,
          force: options.force === true,
          perfSource: options.perfSource,
        }),
      ]);
      if (identityResult.status === "rejected") {
        throw identityResult.reason;
      }
      if (profileImageResult.status === "rejected") {
        throw profileImageResult.reason;
      }
      return {
        name: this.name,
        profileImageURL: this.profileImageURL,
      };
    },
  },
});

export { usePersonaStore };
