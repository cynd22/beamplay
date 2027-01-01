// kms_spike: can beamplay present straight to the display, with no compositor?
//
// Opens the monitor through VK_KHR_display (Mesa drives KMS itself), asks for
// an HDR10 PQ swapchain, shows a dim static test pattern and logs when every
// frame reached the screen. Run it from a text VT (Ctrl+Alt+F3), not from the
// desktop: KWin holds the display while its session is in front.
//
//   kms_spike --list                 what the driver offers; sets no mode (also VT only)
//   kms_spike [--output DP-1] [--hz 240] [--seconds 15] [--sdr] [--log FILE]
//             (--output is the kernel connector name; default DP-1)
//
// Pattern, left to right: grey 25 / 50 / 100 / 203 / 300 nits, then BT.2020
// red, green, blue at 80 nits; a thin dim bar drifts along the bottom so a
// stutter is visible. Ctrl+C stops early.
#define _GNU_SOURCE
#include <fcntl.h>
#include <math.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include <vulkan/vulkan.h>
#include <xf86drm.h>
#include <xf86drmMode.h>

#define CHECK(call) do { VkResult r_ = (call); if (r_ != VK_SUCCESS) { fprintf(out, "FAIL %s -> VkResult %d\n", #call, r_); fflush(out); exit(1); } } while (0)

static FILE *out;
static volatile sig_atomic_t stop;
static void on_signal(int s) { (void)s; stop = 1; }
static int64_t now_ns(void) { struct timespec t; clock_gettime(CLOCK_MONOTONIC, &t); return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec; }

// SMPTE ST 2084 inverse EOTF: nits -> code value 0..1.
static float pq(double nits) {
  double y = pow(nits / 10000.0, 0.1593017578125);
  return (float)pow((0.8359375 + 18.8515625 * y) / (1.0 + 18.6875 * y), 78.84375);
}
static float sdr(double nits) { double v = nits / 300.0; return (float)pow(v > 1 ? 1 : v, 1 / 2.2); }

static int has_ext(const VkExtensionProperties *e, uint32_t n, const char *name) {
  for (uint32_t i = 0; i < n; i++) if (!strcmp(e[i].extensionName, name)) return 1;
  return 0;
}

// --- DRM side: read-only view of what the kernel is actually driving ---------
struct drm_view { int fd; uint32_t connector, crtc; };

static int drm_find(struct drm_view *v, const char *want, uint32_t w, uint32_t h) {
  for (int card = 0; card < 16; card++) {
    char path[32]; snprintf(path, sizeof path, "/dev/dri/card%d", card);
    int fd = open(path, O_RDONLY | O_CLOEXEC); if (fd < 0) continue;
    drmModeRes *res = drmModeGetResources(fd);
    for (int i = 0; res && i < res->count_connectors; i++) {
      drmModeConnector *c = drmModeGetConnectorCurrent(fd, res->connectors[i]); if (!c) continue;
      char name[64]; const char *type = drmModeGetConnectorTypeName(c->connector_type);
      snprintf(name, sizeof name, "%s-%u", type ? type : "?", c->connector_type_id);
      drmModeEncoder *e = c->encoder_id ? drmModeGetEncoder(fd, c->encoder_id) : NULL;
      drmModeCrtc *crtc = e && e->crtc_id ? drmModeGetCrtc(fd, e->crtc_id) : NULL;
      int match = c->connection == DRM_MODE_CONNECTED && crtc && crtc->mode_valid &&
                  (want ? !strcmp(name, want) : crtc->mode.hdisplay == w && crtc->mode.vdisplay == h);
      if (match) {
        v->fd = fd; v->connector = c->connector_id; v->crtc = crtc->crtc_id;
        fprintf(out, "drm: %s %s connector %u crtc %u mode %ux%u@%u\n", path, name, v->connector, v->crtc, crtc->mode.hdisplay, crtc->mode.vdisplay, crtc->mode.vrefresh);
      }
      if (crtc) drmModeFreeCrtc(crtc);
      if (e) drmModeFreeEncoder(e);
      drmModeFreeConnector(c);
      if (match) { drmModeFreeResources(res); return 1; }
    }
    if (res) drmModeFreeResources(res);
    close(fd);
  }
  return 0;
}

// The driver names displays by EDID product name, so a connector name is
// resolved here and handed to the driver by id. Must run after the driver
// enumerated its devices (it opens the card, becomes master and releases it);
// an open with no master makes this fd the master, so give that straight back.
static int find_connector(const char *want, int *out_fd, uint32_t *connector) {
  for (int card = 0; card < 16; card++) {
    char path[32]; snprintf(path, sizeof path, "/dev/dri/card%d", card);
    int fd = open(path, O_RDONLY | O_CLOEXEC); if (fd < 0) continue;
    int dropped = drmDropMaster(fd);
    drmModeRes *res = drmModeGetResources(fd); int found = 0;
    for (int i = 0; res && i < res->count_connectors && !found; i++) {
      drmModeConnector *c = drmModeGetConnectorCurrent(fd, res->connectors[i]); if (!c) continue;
      char name[64]; const char *type = drmModeGetConnectorTypeName(c->connector_type);
      snprintf(name, sizeof name, "%s-%u", type ? type : "?", c->connector_type_id);
      if (!strcmp(name, want) && c->connection == DRM_MODE_CONNECTED) { found = 1; *connector = c->connector_id; }
      drmModeFreeConnector(c);
    }
    if (res) drmModeFreeResources(res);
    if (found) { *out_fd = fd; fprintf(out, "connector %s: %s id %u (this fd %s the DRM master on open)\n", want, path, *connector, dropped == 0 ? "was made" : "was not"); return 1; }
    close(fd);
  }
  return 0;
}
// After the first flips the connector has a CRTC: resolve it on the same fd.
static int drm_resolve(struct drm_view *v) {
  drmModeConnector *c = drmModeGetConnectorCurrent(v->fd, v->connector); if (!c) return 0;
  drmModeEncoder *e = c->encoder_id ? drmModeGetEncoder(v->fd, c->encoder_id) : NULL;
  drmModeCrtc *crtc = e && e->crtc_id ? drmModeGetCrtc(v->fd, e->crtc_id) : NULL;
  int ok = crtc && crtc->mode_valid;
  if (ok) { v->crtc = crtc->crtc_id; fprintf(out, "drm: connector %u crtc %u mode %ux%u@%u\n", v->connector, v->crtc, crtc->mode.hdisplay, crtc->mode.vdisplay, crtc->mode.vrefresh); }
  if (crtc) drmModeFreeCrtc(crtc);
  if (e) drmModeFreeEncoder(e);
  drmModeFreeConnector(c);
  return ok;
}

// What the connector is signalling right now: the proof HDR did or didn't engage.
static void drm_report_signal(const struct drm_view *v, const char *when) {
  drmModeObjectProperties *props = drmModeObjectGetProperties(v->fd, v->connector, DRM_MODE_OBJECT_CONNECTOR);
  if (!props) { fprintf(out, "signal(%s): connector properties unreadable\n", when); return; }
  fprintf(out, "signal(%s):", when);
  for (uint32_t i = 0; i < props->count_props; i++) {
    drmModePropertyRes *p = drmModeGetProperty(v->fd, props->props[i]); if (!p) continue;
    uint64_t val = props->prop_values[i];
    if (!strcmp(p->name, "Colorspace") || !strcmp(p->name, "max bpc") || !strcmp(p->name, "vrr_capable")) {
      const char *label = NULL;
      for (int e = 0; e < p->count_enums; e++) if (p->enums[e].value == val) label = p->enums[e].name;
      if (label) fprintf(out, " %s=%s", p->name, label); else fprintf(out, " %s=%llu", p->name, (unsigned long long)val);
    } else if (!strcmp(p->name, "HDR_OUTPUT_METADATA")) {
      drmModePropertyBlobRes *b = val ? drmModeGetPropertyBlob(v->fd, (uint32_t)val) : NULL;
      // struct hdr_output_metadata: u32 type, then infoframe whose first byte is the EOTF (2 = PQ).
      if (b && b->length > 4) fprintf(out, " HDR_OUTPUT_METADATA=eotf %u (2 is PQ)", ((const uint8_t *)b->data)[4]);
      else fprintf(out, " HDR_OUTPUT_METADATA=%s", val ? "blob unreadable" : "none");
      if (b) drmModeFreePropertyBlob(b);
    }
    drmModeFreeProperty(p);
  }
  fprintf(out, "\n");
  drmModeFreeObjectProperties(props);
}

static int drm_sequence(const struct drm_view *v, uint64_t *seq, int64_t *ns) {
  struct drm_crtc_get_sequence s = {.crtc_id = v->crtc};
  if (drmIoctl(v->fd, DRM_IOCTL_CRTC_GET_SEQUENCE, &s) || !s.active) return 0;
  *seq = s.sequence; *ns = s.sequence_ns; return 1;
}

struct sample { int64_t acquire_ns, present_ns, shown_ns, seq_ns; uint64_t seq; };

int main(int argc, char **argv) {
  const char *want = "DP-1", *log_path = "kms_spike.log"; double hz = 0, seconds = 15; int list = 0, force_sdr = 0;
  for (int i = 1; i < argc; i++) {
    if (!strcmp(argv[i], "--list")) list = 1;
    else if (!strcmp(argv[i], "--sdr")) force_sdr = 1;
    else if (!strcmp(argv[i], "--output") && i + 1 < argc) want = argv[++i];
    else if (!strcmp(argv[i], "--hz") && i + 1 < argc) hz = atof(argv[++i]);
    else if (!strcmp(argv[i], "--seconds") && i + 1 < argc) seconds = atof(argv[++i]);
    else if (!strcmp(argv[i], "--log") && i + 1 < argc) log_path = argv[++i];
    else { fprintf(stderr, "usage: kms_spike [--list] [--output NAME] [--hz N] [--seconds N] [--sdr] [--log FILE]\n"); return 2; }
  }
  // The screen belongs to us while running, so everything goes to a file too.
  out = list ? stdout : fopen(log_path, "w");
  if (!out) { perror(log_path); return 1; }
  signal(SIGINT, on_signal); signal(SIGTERM, on_signal);

  // --- instance, physical device, display, mode --------------------------------
  const char *inst_ext[] = {VK_KHR_SURFACE_EXTENSION_NAME, VK_KHR_DISPLAY_EXTENSION_NAME, VK_EXT_SWAPCHAIN_COLOR_SPACE_EXTENSION_NAME, VK_KHR_GET_SURFACE_CAPABILITIES_2_EXTENSION_NAME, VK_EXT_DIRECT_MODE_DISPLAY_EXTENSION_NAME, VK_EXT_ACQUIRE_DRM_DISPLAY_EXTENSION_NAME};
  VkApplicationInfo app = {.sType = VK_STRUCTURE_TYPE_APPLICATION_INFO, .pApplicationName = "kms_spike", .apiVersion = VK_API_VERSION_1_3};
  VkInstanceCreateInfo ici = {.sType = VK_STRUCTURE_TYPE_INSTANCE_CREATE_INFO, .pApplicationInfo = &app, .enabledExtensionCount = 6, .ppEnabledExtensionNames = inst_ext};
  VkInstance inst; CHECK(vkCreateInstance(&ici, NULL, &inst));

  VkPhysicalDevice devs[8]; uint32_t ndev = 8; vkEnumeratePhysicalDevices(inst, &ndev, devs);
  VkPhysicalDevice phys = VK_NULL_HANDLE; VkDisplayPropertiesKHR disp = {0}; VkDisplayModePropertiesKHR mode = {0}; int found = 0;
  struct drm_view view = {.fd = -1};
  int have_connector = find_connector(want, &view.fd, &view.connector);
  PFN_vkGetDrmDisplayEXT get_display = (PFN_vkGetDrmDisplayEXT)vkGetInstanceProcAddr(inst, "vkGetDrmDisplayEXT");
  if (!have_connector) fprintf(out, "no connected connector named %s; falling back to the largest display the driver lists\n", want);
  for (uint32_t d = 0; d < ndev && !found; d++) {
    VkDisplayPropertiesKHR dp[16]; uint32_t n = 16;
    if (vkGetPhysicalDeviceDisplayPropertiesKHR(devs[d], &n, dp) < 0) continue;
    VkDisplayKHR target = VK_NULL_HANDLE;
    if (have_connector && get_display && n) { VkResult gr = get_display(devs[d], view.fd, view.connector, &target); fprintf(out, "vkGetDrmDisplayEXT -> VkResult %d\n", gr); if (gr != VK_SUCCESS) target = VK_NULL_HANDLE; }
    uint64_t best_px = 0;
    for (uint32_t i = 0; i < n; i++) {
      VkDisplayModePropertiesKHR m[256]; uint32_t nm = 256; vkGetDisplayModePropertiesKHR(devs[d], dp[i].display, &nm, m);
      uint64_t px = (uint64_t)dp[i].physicalResolution.width * dp[i].physicalResolution.height;
      fprintf(out, "display \"%s\" native %ux%u, %u modes\n", dp[i].displayName ? dp[i].displayName : "(no name)", dp[i].physicalResolution.width, dp[i].physicalResolution.height, nm);
      if (list) for (uint32_t k = 0; k < nm; k++) fprintf(out, "  %ux%u @ %.3f Hz\n", m[k].parameters.visibleRegion.width, m[k].parameters.visibleRegion.height, m[k].parameters.refreshRate / 1000.0);
      if (target != VK_NULL_HANDLE ? dp[i].display != target : px <= best_px) continue;
      // Native resolution; the requested refresh if given, else the fastest.
      int pick = -1;
      for (uint32_t k = 0; k < nm; k++) {
        if (m[k].parameters.visibleRegion.width != dp[i].physicalResolution.width || m[k].parameters.visibleRegion.height != dp[i].physicalResolution.height) continue;
        double r = m[k].parameters.refreshRate / 1000.0, cur = pick < 0 ? -1 : m[pick].parameters.refreshRate / 1000.0;
        if (pick < 0 || (hz > 0 ? fabs(r - hz) < fabs(cur - hz) : r > cur)) pick = (int)k;
      }
      if (pick < 0) continue;
      best_px = px; phys = devs[d]; disp = dp[i]; mode = m[pick]; found = 1;
    }
  }
  if (!found) { fprintf(out, "FAIL no display%s%s the driver can take. The driver lists displays only when this program can own the screen: run it from a text VT (Ctrl+Alt+F3), not inside the desktop session.\n", want ? " matching " : "", want ? want : ""); fflush(out); return 1; }
  VkExtent2D ext = mode.parameters.visibleRegion;
  fprintf(out, "chosen: \"%s\" %ux%u @ %.3f Hz\n", disp.displayName ? disp.displayName : "(no name)", ext.width, ext.height, mode.parameters.refreshRate / 1000.0);

  // --- plane and surface -------------------------------------------------------
  VkDisplayPlanePropertiesKHR planes[32]; uint32_t nplanes = 32; vkGetPhysicalDeviceDisplayPlanePropertiesKHR(phys, &nplanes, planes);
  int plane = -1;
  for (uint32_t p = 0; p < nplanes && plane < 0; p++) {
    if (planes[p].currentDisplay && planes[p].currentDisplay != disp.display) continue;
    VkDisplayKHR sup[16]; uint32_t ns = 16; vkGetDisplayPlaneSupportedDisplaysKHR(phys, p, &ns, sup);
    for (uint32_t s = 0; s < ns; s++) if (sup[s] == disp.display) plane = (int)p;
  }
  if (plane < 0) { fprintf(out, "FAIL no plane can show this display (%u planes)\n", nplanes); return 1; }
  VkDisplaySurfaceCreateInfoKHR sci = {.sType = VK_STRUCTURE_TYPE_DISPLAY_SURFACE_CREATE_INFO_KHR, .displayMode = mode.displayMode, .planeIndex = (uint32_t)plane, .planeStackIndex = planes[plane].currentStackIndex, .transform = VK_SURFACE_TRANSFORM_IDENTITY_BIT_KHR, .globalAlpha = 1.0f, .alphaMode = VK_DISPLAY_PLANE_ALPHA_OPAQUE_BIT_KHR, .imageExtent = ext};
  VkSurfaceKHR surface; CHECK(vkCreateDisplayPlaneSurfaceKHR(inst, &sci, NULL, &surface));

  VkSurfaceFormatKHR fmts[64]; uint32_t nfmt = 64; CHECK(vkGetPhysicalDeviceSurfaceFormatsKHR(phys, surface, &nfmt, fmts));
  VkSurfaceFormatKHR fmt = fmts[0]; int hdr = 0;
  for (uint32_t i = 0; i < nfmt; i++) {
    int ten = fmts[i].format == VK_FORMAT_A2B10G10R10_UNORM_PACK32 || fmts[i].format == VK_FORMAT_A2R10G10B10_UNORM_PACK32;
    fprintf(out, "surface format %d colorspace %d%s\n", fmts[i].format, fmts[i].colorSpace, fmts[i].colorSpace == VK_COLOR_SPACE_HDR10_ST2084_EXT ? " (HDR10 PQ)" : "");
    if (!force_sdr && ten && fmts[i].colorSpace == VK_COLOR_SPACE_HDR10_ST2084_EXT && !hdr) { fmt = fmts[i]; hdr = 1; }
  }
  if (!hdr) for (uint32_t i = 0; i < nfmt; i++) if (fmts[i].colorSpace == VK_COLOR_SPACE_SRGB_NONLINEAR_KHR && (fmts[i].format == VK_FORMAT_B8G8R8A8_UNORM || fmts[i].format == VK_FORMAT_R8G8B8A8_UNORM)) { fmt = fmts[i]; break; }
  fprintf(out, "HDR10 PQ swapchain: %s\n", hdr ? "offered, using it" : force_sdr ? "skipped (--sdr)" : "NOT offered by the driver for this display");

  VkExtensionProperties dext[512]; uint32_t ndext = 512; vkEnumerateDeviceExtensionProperties(phys, NULL, &ndext, dext);
  int has_meta = has_ext(dext, ndext, VK_EXT_HDR_METADATA_EXTENSION_NAME);
  int has_wait = has_ext(dext, ndext, VK_KHR_PRESENT_ID_EXTENSION_NAME) && has_ext(dext, ndext, VK_KHR_PRESENT_WAIT_EXTENSION_NAME);
  fprintf(out, "device extensions: hdr_metadata=%d present_id+present_wait=%d present_timing=%d\n", has_meta, has_wait, has_ext(dext, ndext, "VK_EXT_present_timing"));
  // Would the driver report exact per-present flip times itself? (A later, more exact feedback source.)
  PFN_vkGetPhysicalDeviceSurfaceCapabilities2KHR caps2 = (PFN_vkGetPhysicalDeviceSurfaceCapabilities2KHR)vkGetInstanceProcAddr(inst, "vkGetPhysicalDeviceSurfaceCapabilities2KHR");
  if (caps2) {
    VkPresentTimingSurfaceCapabilitiesEXT timing = {.sType = VK_STRUCTURE_TYPE_PRESENT_TIMING_SURFACE_CAPABILITIES_EXT};
    VkSurfaceCapabilities2KHR c2 = {.sType = VK_STRUCTURE_TYPE_SURFACE_CAPABILITIES_2_KHR, .pNext = &timing};
    VkPhysicalDeviceSurfaceInfo2KHR info2 = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_SURFACE_INFO_2_KHR, .surface = surface};
    VkResult r2 = caps2(phys, &info2, &c2);
    fprintf(out, "present timing on this surface: query=%d supported=%u stages=0x%x\n", r2, timing.presentTimingSupported, timing.presentStageQueries);
  }
  if (list) { fprintf(out, "list only: nothing was shown and no mode was set\n"); return 0; }

  // --- device, swapchain -------------------------------------------------------
  VkQueueFamilyProperties qf[16]; uint32_t nqf = 16; vkGetPhysicalDeviceQueueFamilyProperties(phys, &nqf, qf);
  int family = -1;
  for (uint32_t i = 0; i < nqf && family < 0; i++) { VkBool32 ok = 0; vkGetPhysicalDeviceSurfaceSupportKHR(phys, i, surface, &ok); if (ok && (qf[i].queueFlags & VK_QUEUE_GRAPHICS_BIT)) family = (int)i; }
  if (family < 0) { fprintf(out, "FAIL no queue family presents to this surface\n"); return 1; }
  const char *dev_ext[4]; uint32_t ndev_ext = 0; dev_ext[ndev_ext++] = VK_KHR_SWAPCHAIN_EXTENSION_NAME;
  if (has_meta) dev_ext[ndev_ext++] = VK_EXT_HDR_METADATA_EXTENSION_NAME;
  if (has_wait) { dev_ext[ndev_ext++] = VK_KHR_PRESENT_ID_EXTENSION_NAME; dev_ext[ndev_ext++] = VK_KHR_PRESENT_WAIT_EXTENSION_NAME; }
  VkPhysicalDevicePresentWaitFeaturesKHR fwait = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_WAIT_FEATURES_KHR, .presentWait = VK_TRUE};
  VkPhysicalDevicePresentIdFeaturesKHR fid = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_PRESENT_ID_FEATURES_KHR, .pNext = &fwait, .presentId = VK_TRUE};
  VkPhysicalDeviceVulkan13Features f13 = {.sType = VK_STRUCTURE_TYPE_PHYSICAL_DEVICE_VULKAN_1_3_FEATURES, .pNext = has_wait ? &fid : NULL, .dynamicRendering = VK_TRUE};
  float prio = 1.0f;
  VkDeviceQueueCreateInfo qci = {.sType = VK_STRUCTURE_TYPE_DEVICE_QUEUE_CREATE_INFO, .queueFamilyIndex = (uint32_t)family, .queueCount = 1, .pQueuePriorities = &prio};
  VkDeviceCreateInfo dci = {.sType = VK_STRUCTURE_TYPE_DEVICE_CREATE_INFO, .pNext = &f13, .queueCreateInfoCount = 1, .pQueueCreateInfos = &qci, .enabledExtensionCount = ndev_ext, .ppEnabledExtensionNames = dev_ext};
  VkDevice dev; CHECK(vkCreateDevice(phys, &dci, NULL, &dev));
  VkQueue queue; vkGetDeviceQueue(dev, (uint32_t)family, 0, &queue);
  // Extension entry points are not exported by the loader library.
  PFN_vkSetHdrMetadataEXT set_hdr_metadata = (PFN_vkSetHdrMetadataEXT)vkGetDeviceProcAddr(dev, "vkSetHdrMetadataEXT");
  PFN_vkWaitForPresentKHR wait_for_present = (PFN_vkWaitForPresentKHR)vkGetDeviceProcAddr(dev, "vkWaitForPresentKHR");
  if (!wait_for_present) has_wait = 0;

  VkSurfaceCapabilitiesKHR caps; CHECK(vkGetPhysicalDeviceSurfaceCapabilitiesKHR(phys, surface, &caps));
  uint32_t want_images = caps.minImageCount > 3 ? caps.minImageCount : 3;
  if (caps.maxImageCount && want_images > caps.maxImageCount) want_images = caps.maxImageCount;
  VkSwapchainCreateInfoKHR swci = {.sType = VK_STRUCTURE_TYPE_SWAPCHAIN_CREATE_INFO_KHR, .surface = surface, .minImageCount = want_images, .imageFormat = fmt.format, .imageColorSpace = fmt.colorSpace, .imageExtent = ext, .imageArrayLayers = 1, .imageUsage = VK_IMAGE_USAGE_COLOR_ATTACHMENT_BIT, .imageSharingMode = VK_SHARING_MODE_EXCLUSIVE, .preTransform = VK_SURFACE_TRANSFORM_IDENTITY_BIT_KHR, .compositeAlpha = VK_COMPOSITE_ALPHA_OPAQUE_BIT_KHR, .presentMode = VK_PRESENT_MODE_FIFO_KHR, .clipped = VK_TRUE};
  VkSwapchainKHR swap; CHECK(vkCreateSwapchainKHR(dev, &swci, NULL, &swap));
  if (hdr && has_meta && set_hdr_metadata) {
    // BT.2020 primaries, D65; 400-nit mastering peak to match the panel's HDR mode.
    VkHdrMetadataEXT md = {.sType = VK_STRUCTURE_TYPE_HDR_METADATA_EXT, .displayPrimaryRed = {0.708f, 0.292f}, .displayPrimaryGreen = {0.170f, 0.797f}, .displayPrimaryBlue = {0.131f, 0.046f}, .whitePoint = {0.3127f, 0.3290f}, .maxLuminance = 400.0f, .minLuminance = 0.0f, .maxContentLightLevel = 400.0f, .maxFrameAverageLightLevel = 100.0f};
    set_hdr_metadata(dev, 1, &swap, &md);
  }
  VkImage images[8]; uint32_t nimg = 8; CHECK(vkGetSwapchainImagesKHR(dev, swap, &nimg, images));
  VkImageView views[8];
  for (uint32_t i = 0; i < nimg; i++) {
    VkImageViewCreateInfo vci = {.sType = VK_STRUCTURE_TYPE_IMAGE_VIEW_CREATE_INFO, .image = images[i], .viewType = VK_IMAGE_VIEW_TYPE_2D, .format = fmt.format, .subresourceRange = {VK_IMAGE_ASPECT_COLOR_BIT, 0, 1, 0, 1}};
    CHECK(vkCreateImageView(dev, &vci, NULL, &views[i]));
  }
  fprintf(out, "swapchain: %u images, format %d, colorspace %d, FIFO\n", nimg, fmt.format, fmt.colorSpace);

  VkCommandPoolCreateInfo pci = {.sType = VK_STRUCTURE_TYPE_COMMAND_POOL_CREATE_INFO, .flags = VK_COMMAND_POOL_CREATE_RESET_COMMAND_BUFFER_BIT, .queueFamilyIndex = (uint32_t)family};
  VkCommandPool pool; CHECK(vkCreateCommandPool(dev, &pci, NULL, &pool));
  VkCommandBufferAllocateInfo cai = {.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_ALLOCATE_INFO, .commandPool = pool, .level = VK_COMMAND_BUFFER_LEVEL_PRIMARY, .commandBufferCount = 1};
  VkCommandBuffer cmd; CHECK(vkAllocateCommandBuffers(dev, &cai, &cmd));
  VkSemaphoreCreateInfo sem_ci = {.sType = VK_STRUCTURE_TYPE_SEMAPHORE_CREATE_INFO};
  VkSemaphore acquired, rendered; CHECK(vkCreateSemaphore(dev, &sem_ci, NULL, &acquired)); CHECK(vkCreateSemaphore(dev, &sem_ci, NULL, &rendered));
  VkFenceCreateInfo fci = {.sType = VK_STRUCTURE_TYPE_FENCE_CREATE_INFO};
  VkFence fence; CHECK(vkCreateFence(dev, &fci, NULL, &fence));

  // --- the pattern -------------------------------------------------------------
  float (*enc)(double) = hdr ? pq : sdr;
  const double greys[5] = {25, 50, 100, 203, 300};
  VkClearAttachment patch[9]; VkClearRect rect[9];
  uint32_t pw = ext.width / 12, ph = ext.height / 6, gap = pw / 4, x0 = (ext.width - 8 * pw - 7 * gap) / 2, y0 = ext.height / 2 - ph / 2;
  for (int i = 0; i < 8; i++) {
    float v = i < 5 ? enc(greys[i]) : enc(80);
    VkClearColorValue c = {.float32 = {i < 5 || i == 5 ? v : 0, i < 5 || i == 6 ? v : 0, i < 5 || i == 7 ? v : 0, 1}};
    patch[i] = (VkClearAttachment){.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT, .colorAttachment = 0, .clearValue = {.color = c}};
    rect[i] = (VkClearRect){.rect = {{(int32_t)(x0 + (uint32_t)i * (pw + gap)), (int32_t)y0}, {pw, ph}}, .baseArrayLayer = 0, .layerCount = 1};
  }
  float bar = enc(40);
  patch[8] = (VkClearAttachment){.aspectMask = VK_IMAGE_ASPECT_COLOR_BIT, .colorAttachment = 0, .clearValue = {.color = {.float32 = {bar, bar, bar, 1}}}};

  size_t cap = (size_t)(seconds * 520) + 64, n = 0;
  struct sample *log = calloc(cap, sizeof *log);
  int have_drm = 0;
  int64_t start = now_ns(), deadline = start + (int64_t)(seconds * 1e9);
  uint64_t frame = 0;

  while (!stop && now_ns() < deadline && n < cap) {
    struct sample s = {0}; uint32_t idx;
    VkResult ar = vkAcquireNextImageKHR(dev, swap, UINT64_MAX, acquired, VK_NULL_HANDLE, &idx);
    if (ar != VK_SUCCESS && ar != VK_SUBOPTIMAL_KHR) { fprintf(out, "FAIL acquire -> VkResult %d at frame %llu\n", ar, (unsigned long long)frame); break; }
    s.acquire_ns = now_ns();

    VkCommandBufferBeginInfo bi = {.sType = VK_STRUCTURE_TYPE_COMMAND_BUFFER_BEGIN_INFO, .flags = VK_COMMAND_BUFFER_USAGE_ONE_TIME_SUBMIT_BIT};
    CHECK(vkBeginCommandBuffer(cmd, &bi));
    VkImageMemoryBarrier to_draw = {.sType = VK_STRUCTURE_TYPE_IMAGE_MEMORY_BARRIER, .dstAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT, .oldLayout = VK_IMAGE_LAYOUT_UNDEFINED, .newLayout = VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL, .srcQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED, .dstQueueFamilyIndex = VK_QUEUE_FAMILY_IGNORED, .image = images[idx], .subresourceRange = {VK_IMAGE_ASPECT_COLOR_BIT, 0, 1, 0, 1}};
    vkCmdPipelineBarrier(cmd, VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT, VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT, 0, 0, NULL, 0, NULL, 1, &to_draw);
    VkRenderingAttachmentInfo att = {.sType = VK_STRUCTURE_TYPE_RENDERING_ATTACHMENT_INFO, .imageView = views[idx], .imageLayout = VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL, .loadOp = VK_ATTACHMENT_LOAD_OP_CLEAR, .storeOp = VK_ATTACHMENT_STORE_OP_STORE, .clearValue = {.color = {.float32 = {0, 0, 0, 1}}}};
    VkRenderingInfo ri = {.sType = VK_STRUCTURE_TYPE_RENDERING_INFO, .renderArea = {{0, 0}, ext}, .layerCount = 1, .colorAttachmentCount = 1, .pColorAttachments = &att};
    vkCmdBeginRendering(cmd, &ri);
    uint32_t bw = 6, bx = (uint32_t)((frame * 4) % (ext.width - bw));
    rect[8] = (VkClearRect){.rect = {{(int32_t)bx, (int32_t)(ext.height - ext.height / 8)}, {bw, ext.height / 16}}, .baseArrayLayer = 0, .layerCount = 1};
    vkCmdClearAttachments(cmd, 9, patch, 9, rect);
    vkCmdEndRendering(cmd);
    VkImageMemoryBarrier to_show = to_draw; to_show.srcAccessMask = VK_ACCESS_COLOR_ATTACHMENT_WRITE_BIT; to_show.dstAccessMask = 0; to_show.oldLayout = VK_IMAGE_LAYOUT_COLOR_ATTACHMENT_OPTIMAL; to_show.newLayout = VK_IMAGE_LAYOUT_PRESENT_SRC_KHR;
    vkCmdPipelineBarrier(cmd, VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT, VK_PIPELINE_STAGE_BOTTOM_OF_PIPE_BIT, 0, 0, NULL, 0, NULL, 1, &to_show);
    CHECK(vkEndCommandBuffer(cmd));

    VkPipelineStageFlags wait_stage = VK_PIPELINE_STAGE_COLOR_ATTACHMENT_OUTPUT_BIT;
    VkSubmitInfo si = {.sType = VK_STRUCTURE_TYPE_SUBMIT_INFO, .waitSemaphoreCount = 1, .pWaitSemaphores = &acquired, .pWaitDstStageMask = &wait_stage, .commandBufferCount = 1, .pCommandBuffers = &cmd, .signalSemaphoreCount = 1, .pSignalSemaphores = &rendered};
    CHECK(vkQueueSubmit(queue, 1, &si, fence));
    uint64_t id = frame + 1;
    VkPresentIdKHR pid = {.sType = VK_STRUCTURE_TYPE_PRESENT_ID_KHR, .swapchainCount = 1, .pPresentIds = &id};
    VkPresentInfoKHR pi = {.sType = VK_STRUCTURE_TYPE_PRESENT_INFO_KHR, .pNext = has_wait ? &pid : NULL, .waitSemaphoreCount = 1, .pWaitSemaphores = &rendered, .swapchainCount = 1, .pSwapchains = &swap, .pImageIndices = &idx};
    VkResult pr = vkQueuePresentKHR(queue, &pi);
    s.present_ns = now_ns();
    if (pr != VK_SUCCESS && pr != VK_SUBOPTIMAL_KHR) { fprintf(out, "FAIL present -> VkResult %d at frame %llu (-13 on the first frame usually means another program still holds the display)\n", pr, (unsigned long long)frame); break; }
    // One frame per refresh: block until this one is on screen, then read the kernel's vblank count.
    if (has_wait) wait_for_present(dev, swap, id, 200000000);
    s.shown_ns = now_ns();
    CHECK(vkWaitForFences(dev, 1, &fence, VK_TRUE, UINT64_MAX)); CHECK(vkResetFences(dev, 1, &fence));
    if (!have_drm && frame == 2) {
      // Opened only after the driver owns the display, so this fd can't take it first.
      have_drm = view.fd >= 0 ? drm_resolve(&view) : drm_find(&view, NULL, ext.width, ext.height);
      if (have_drm) drm_report_signal(&view, "while presenting"); else fprintf(out, "drm: could not find the connector to read back\n");
      fflush(out);
    }
    if (have_drm) drm_sequence(&view, &s.seq, &s.seq_ns);
    log[n++] = s; frame++;
  }
  int64_t end = now_ns();
  vkDeviceWaitIdle(dev);

  // --- verdict -----------------------------------------------------------------
  uint64_t missed = 0, worst = 0, counted = 0; double sum = 0, lo = 1e18, hi = 0;
  for (size_t i = 1; i < n; i++) {
    if (!log[i].seq || !log[i - 1].seq) continue;
    uint64_t d = log[i].seq - log[i - 1].seq; double ms = (log[i].seq_ns - log[i - 1].seq_ns) / 1e6;
    counted++; if (d > 1) missed += d - 1; if (d > worst) worst = d;
    if (d == 1) { sum += ms; if (ms < lo) lo = ms; if (ms > hi) hi = ms; }
  }
  fprintf(out, "frames presented: %zu in %.2f s (%.2f per second; mode says %.3f)\n", n, (end - start) / 1e9, n / ((end - start) / 1e9), mode.parameters.refreshRate / 1000.0);
  if (counted) fprintf(out, "refreshes skipped: %llu over %llu frames (worst gap %llu refreshes); on-time interval min/mean/max %.3f/%.3f/%.3f ms\n", (unsigned long long)missed, (unsigned long long)counted, (unsigned long long)worst, lo, sum / (double)(counted - (missed ? 1 : 0) > 0 ? counted : 1), hi);
  else fprintf(out, "refreshes skipped: unknown (no kernel vblank readings)\n");
  for (size_t i = 1; i < n; i++) if (log[i].seq && log[i - 1].seq && log[i].seq - log[i - 1].seq > 1)
    fprintf(out, "  skip at frame %zu (t=%.3f s): %llu refreshes, acquire->present %.2f ms, present->shown %.2f ms\n", i, (log[i].acquire_ns - start) / 1e9, (unsigned long long)(log[i].seq - log[i - 1].seq), (log[i].present_ns - log[i].acquire_ns) / 1e6, (log[i].shown_ns - log[i].present_ns) / 1e6);
  fprintf(out, "stopped: %s\n", stop ? "signal" : "time up");
  fflush(out);

  vkDestroyFence(dev, fence, NULL); vkDestroySemaphore(dev, acquired, NULL); vkDestroySemaphore(dev, rendered, NULL);
  vkDestroyCommandPool(dev, pool, NULL);
  for (uint32_t i = 0; i < nimg; i++) vkDestroyImageView(dev, views[i], NULL);
  vkDestroySwapchainKHR(dev, swap, NULL); vkDestroySurfaceKHR(inst, surface, NULL);
  vkDestroyDevice(dev, NULL); vkDestroyInstance(inst, NULL);
  if (have_drm) close(view.fd);
  if (out != stdout) fclose(out);
  return 0;
}
