# Defect review after the reorganisation, 2026-11-14

**The idea.** Have many independent reviewers look for real defects, each
with a slice of the code or a method, and accept a finding only with a test
that fails. Then have a different agent replay each finding, try to refute
it, and fix what survives with a permanent regression test.

**Why it exists.** The code was reorganised on 13 November. Tests passed and
pictures were identical, but nobody had looked for defects this hard before
or since.

**Where it lives.** The table below names the regression test for each finding;
the fix is in the code that test covers.
The reviewers' write-ups and the judges' verdict files were working papers
and were not kept in the repository.

**How to run it.** Each regression test runs with its package
(`go test ./internal/<pkg> -run <name>`, or the interface suite for the
`test_*.py` ones). `sh scripts/check.sh --full` runs all of them.

**How to tell whether it worked.** Every evidence test was replayed and
failed before its fix; each regression test passes after. The full check
passes on the combined branch (all Go suites, 549 interface tests), and the
golden picture hashes are unchanged, so no fix here alters a rendered
reference picture.

**What we still do not know.**
- Of the 58 first-round findings the judging step confirmed 53 and marked
  5 as duplicates (the table below lists the 50 judged in the lots merged
  first; the rest are the grille and beam-width findings and two found
  twice by the fuzzing reviewer). 50 of the 53 are fixed here; 3 wait on
  their cost. It refuted none. Every evidence test did fail on replay, but the step has
  not yet shown that it would refuse a wrong finding.
- 52 of the 58 findings were older than the reorganisation; 6 came from it.
  The reviewers checked this against the pre-reorganisation tag themselves.
- Sound and timing fixes (sound realigning after an interruption, silence
  kept for missing audio, cadence choices near half the panel rate) are
  proved by tests, not yet by ordinary viewing.
- Six findings about the grille mask and the horizontal beam width change
  shader arithmetic, so their fixes are not part of this note. They were
  reworked so default looks are bit-identical, but they still cost about
  0.017 ms per refresh; they wait until their pictures are compared.

## Second round, other methods

Fault injection, random sequences of player and interface actions,
long-run and odd-timestamp arithmetic, documented-versus-real behaviour and
static analysis found 52 more. 49 were confirmed and fixed, 3 were
duplicates. The full check passes on the combined result (all Go suites,
602 interface tests, golden pictures unchanged).

Two things the gate caught that the workers could not, because they had no
GPU: one fix made an existing GPU-tier test wait forever (its fake audio
never finished opening; the fake was wrong and was corrected), and two
workers fixed the same paused-frame cancellation weakness in different
ways (a third worker combined them so both regression tests pass).

Mutation testing in the same round found no wrong arithmetic, but did find
changes to the planner, the scheduler and the light budget that no test
noticed; five tests were written to close those gaps and are not yet
merged.

## Findings and their regression tests

| Finding | What went wrong | Verdict | Regression test |
|---|---|---|---|
| present-2 | Each finished KMS child leaves its stderr descriptor open | CONFIRMED | TestHostClosesFinishedPipe |
| present-3 | A listener error leaves kms-host stuck waiting for the running player | CONFIRMED | TestListenerFailureStopsHost (plain and race) |
| gpu-1 | An overflowing subtitle-atlas size causes a panic | CONFIRMED | TestOverlayAtlasSizeOverflow; TestOverlayAtlasHeightOutOfNativeRange |
| gpu-2 | Hiding subtitles reports success when the native update fails | CONFIRMED | TestEmptyOverlayUpdateReportsDeviceFailure |
| ui-core-1 | Reconnecting turns the beam back on after a safety drop | CONFIRMED | `ReconnectAfterSafetyDrop.test_reconnect_does_not_reenable_the_beam`; existing restart and transition-restorat |
| ui-core-2 | Loading another episode erases the previous episode's resume spot | CONFIRMED | `SaveBeforeLoad.test_loading_status_does_not_replace_the_old_files_resume_spot`; `SaveDuringLoad` covers refus |
| ui-core-3 | A later player failure shows an earlier file's error | CONFIRMED | `ErrorAcrossRestarts.test_silent_second_failure_does_not_reuse_the_first_error`. |
| ui-core-4 | Quitting during another video abandons an earlier unsaved shader | CONFIRMED | `PendingShaderWhileAnotherFilePlays.test_quit_cannot_silently_abandon_a_cancelled_pending_shader`, including C |
| ui-core-5 | A typo in a hotkey removes its working default | CONFIRMED | `InvalidBindingFallback.test_bad_chord_keeps_the_actions_default_keys`, plus empty-list, mixed-validity and al |
| ui-core-6 | The first removable drive does not appear if its base folder was absent at launch | CONFIRMED | `FirstMountedDrive.test_mount_base_created_after_launch_is_discovered`, extended through removal and recreatio |
| ui-core-7 | Display discovery fails on a normal launch without a binary override | CONFIRMED | `SavedBinaryInOutputPicker.test_async_output_probe_works_without_a_command_line_binary_override`, including a  |
| ui-core-8 | A folder named ① leaves the file browser loading forever | CONFIRMED | `UnicodeNumericFolder.test_listing_accepts_a_circled_number_folder_name` and `test_browser_finishes_listing_th |
| ui-core-9 | A dead player's shader-save timeout stops the replacement player | CONFIRMED | `StashTimeoutAcrossRestart.test_old_save_timeout_cannot_quit_the_new_player`, extended to late replies; additi |
| ui-core-10 | A malformed temporary shader list prevents the UI from starting | CONFIRMED | `InvalidSuggestedOverride.test_wrong_suggested_type_is_handled_at_controller_startup`, covering integer, boole |
| ui-qml-1 | Seeking makes the bar disappear under a stationary pointer | CONFIRMED | `test_bar_seek_hold.SeekHold.test_seek_release_keeps_the_hover_hold`; also verifies that moving away after rel |
| ui-qml-2 | An audio-offset status update silently eats the next menu click | CONFIRMED | `test_menu_press.MenuPress.test_offset_status_during_press_does_not_eat_the_next_click`. |
| ui-qml-3 | A long track title makes the menu wider than the entire output | CONFIRMED | `test_menu_width.MenuWidth.test_long_track_title_stays_within_the_output` now covers 1920×1080 and 640×480 plu |
| ui-qml-5 | A fast player connection leaves the asynchronously loaded bar hidden | CONFIRMED | `test_overlay_late_attach.LateOverlay.test_connect_before_async_overlay_ready_still_shows_the_bar`; `test_over |
| ui-qml-7 | Capturing an existing hotkey opens dialogs or quits the application | CONFIRMED | `test_hotkey_capture.CaptureShortcuts.test_capture_ctrl_o_does_not_open_the_file_dialog` and `test_capture_ctr |
| cmd-1 | Fullscreen is ignored for four calibration patterns | CONFIRMED | `TestPatternFullscreen`, covering enable, inherit and explicit disable for t1/t2/t4/t4m through `--check`. |
| cmd-2 | Non-finite timing flags are accepted and A/B results cannot be saved | CONFIRMED | `TestNonfinitePlayAndCompareStart`, `TestNonfiniteABTiming`. |
| cmd-3 | Bulk shader edits can leave the actual setting unchanged | CONFIRMED | `DuplicateKeys.test_setting_duplicate_changes_effective_value`, `DuplicateKeys.test_show_reports_effective_val |
| cmd-4 | The A/B performance report undercounts missed refreshes | CONFIRMED | `BatchedMisses.test_report_counts_refreshes_instead_of_notifications` (five refreshes, two episodes). |
| cmd-5 | The A/B report counts a beam-off gap as beam-on exposure | CONFIRMED | `BeamExposure.test_rearming_does_not_count_the_off_gap_as_beam_on`, checking twenty seconds and both exact int |
| cmd-6 | The frame-suite report always loses untimed discarded presents | CONFIRMED | `DiscardedPresents.test_frame_suite_counts_discarded_feedback`, including two excluded startup discards and on |
| cmd-7 | Strict object-code verification can certify different programs as identical | CONFIRMED | `SplitDataComparison.test_strict_comparison_rejects_changed_data_in_second_c_file`, `test_changed_data_relocat |
| cmd-8 | Dependency checking rejects a quoted compiler path that Go can use | CONFIRMED | `QuotedCompiler.test_quoted_compiler_path_works_for_go_and_preflight`, `Dependencies.test_quoted_compiler_argu |
| cmd-9 | Asking for subcommand help exits with a failure | CONFIRMED | `TestSubcommandHelpProcess`, observing successful process exits for top-level and ten subcommand help paths, w |
| cmd-10 | Performance suites exit successfully when every player run fails | CONFIRMED | `FailedSuiteRuns.test_frame_suite_propagates_failed_player`, `test_ab_suite_propagates_failed_players`, `test_ |
| player-1 | Pausing while a file loads can leave the picture black | CONFIRMED | TestPausedLoadReplacesTransitionBlack (load_pause_test.go). |
| player-2 | Changing a shader can discard the loaded file's subtitle choice | CONFIRMED | TestLoadedSubtitleChoiceSurvivesLookResize (load_subtitle_resize_test.go), using the real decoder and libass. |
| player-4 | A shader's new brightness applies to the old picture before the switch | CONFIRMED | TestLookWhiteWaitsForPictureAdoption and TestLookWhiteKeepsTuningUntilAdoption (look_budget_test.go). |
| conc-1 | Cancelling a stalled file load leaves its native reader running | CONFIRMED | TestLoadRejectsPipeWithoutBlocking and TestLoadAlreadyCancelledDoesNotOpen (load_file_type_test.go). |
| conc-2 | Finished subtitle loads accumulate cancellation contexts until playback ends | CONFIRMED | TestSubSwitchReleasesFinishedContexts (subtitle_context_test.go), success and error paths; three race-detector |
| seams-2 | One folder's subtitle choice leaks into another folder | CONFIRMED | TestSubtitleMemoryDoesNotEscapeItsFolder (folder_subtitle_test.go), TestParseLoad, and UI MatchTrack/Commands  |
| control-1 | Rapid relative seeks lose distance | CONFIRMED | TestControlRelativeSeeksCompose; TestPlayerRelativeSeeksAccumulateBeforeLanding. |
| control-2 | Loading a differently letterboxed film keeps the old light boundary | CONFIRMED | TestLoadUpdatesPictureFrame, covering both loading directions. |
| control-3 | Accepted positive time arguments overflow into negative decoder seeks | CONFIRMED | TestControlTimeArgumentsFitDecoder. |
| player-3 | Rapid relative seeks lose earlier presses | CONFIRMED | TestPlayerRelativeSeeksAccumulateBeforeLanding. |
| seams-1 | A tuning slider silently loses most of the requested adjustment | CONFIRMED | TestSliderTuneSliderReachesRequestedValue; TestQmlSliderTargetSurvivesControlPoll; test_tune_panel_values_and_ |
| seams-3 | Accepted bloom tuning can make the shader impossible to save | CONFIRMED | TestTuneAcceptedBloomTuningCanBeSaved; TestTuneBloomValidAfterWidthReduction. |
| ui-qml-4 | The tune slider sends eight successful steps but the picture moves one | DUPLICATE of seams-1 | TestQmlSliderTargetSurvivesControlPoll. |
| ui-qml-6 | Dragging bloom to zero can leave bloom enabled even if every step runs | CONFIRMED | TestBloomSliderBloomZeroWithEveryStepApplied; TuneEndpoint.test_bloom_slider_can_reach_zero_from_a_shipped_pre |
| timing-1 | 120p loses its legal beam cadence when the panel is slightly below 240 Hz | CONFIRMED | TestHalfPanelMeasuredRate (nominal 240 and measured 239.998 planning inputs). |
| timing-2 | rounding a fractional VFR override can reject an exact legal tube rate | CONFIRMED | TestVFRFractionalExactGrid; existing TestVFRCRTOverrideKeepsTimestamps and TestVFRCRTOverrideGuards; corrected |
| timing-3 | seam slew lets fixed-rate playback exceed its speed limit | CONFIRMED | TestSlewPreservesPlaybackSpeedBound, covering default slew at 30.14 fps and accepted 0.1 slew at 30 fps. |
| present-1 | A delayed input poll hides later discarded presents from the startup gate | CONFIRMED | TestFeedbackBatchRetainsTrailingDiscard, TestFeedbackBatchOverflowReportsGap (fullscreen and away), TestStartu |
| media-1 | One of two simultaneous captions disappears | CONFIRMED | `TestSimultaneousTextEventsSurvive`; existing `TestLoadTrackReadsEveryEvent` also verifies live reads and seek |
| media-2 | A drained sound queue leaves sound permanently late | CONFIRMED | `TestUnderrunRecoversSync`; `TestDriftCorrectionIgnoresStaleClockAndUnderrun` covers the noisy-device model. T |
| media-3 | A timestamp gap makes every later sound play early | CONFIRMED | `TestAudioTimestampGapPreserved`, `TestTimelineSilenceIsBounded`, and strengthened `TestSeekOffsetGapInsideRes |

## Second-round findings and their regression tests

| Finding | What went wrong | Verdict | Regression test |
|---|---|---|---|
| sequences-1 | A bad shader path can stop every player control, including quit | CONFIRMED | TestLookFIFOLeavesQuitResponsive (failed before, passes after). |
| sequences-3 | Rapid audio-offset settings add together instead of reaching the final value | CONFIRMED | TestAbsoluteAudioOffsetUsesLatestRequest, TestRandomAudioOffsetPublication; pass under race. |
| sequences-4 | Waiting at the end of a film makes backward seeking land in the wrong place | CONFIRMED | TestEOFWaitThenSeekBack, TestCompletedPlaybackClampsLateClock. |
| sequences-5 | Partial notifications reset video position and beam readiness | CONFIRMED | TestSubtitleFailurePreservesPlaybackState, TestEOFNotificationPreservesPosition, TestSubtitleErrorDoesNotReset |
| sequences-6 | Cancelling a window change still reports that the player is windowed | CONFIRMED | TestCancelFullscreenLeaveClearsWindowedReason; surrounding fullscreen CPU tests also pass. |
| sequences-7 | An invalid argument's error reply loses its request ID | CONFIRMED | TestBadArgumentReplyKeepsRequestID; fails before and passes after under race using a process-local Unix socket |
| faults-2 | One failed subtitle-file read disables every embedded track until reload | CONFIRMED | TestSubtitleSwitchRetriesAfterFileReturns; passes under race, alongside TestTrackStoreReadsOnceAtIdlePriority' |
| faults-7 | A subtitle error resets the current position and can send a seek to the beginning | DUPLICATE of sequences-5 | TestSubtitleErrorDoesNotResetSeekPosition; passes under race. |
| longrun-5 | Fallback video timing disagrees with the speed sent to sound | CONFIRMED | TestFallbackClockAgreesWithAudioSpeed; passes under race. |
| longrun-8 | End-of-file is announced before the final picture or sound ends | CONFIRMED | TestEOFWaitsForFinalFrameAndAudio, TestPlaybackEndIncludesLastFrameDuration, TestPlaybackCompletionWaitsForAud |
| sequences-2 | A failed track change can leave the previous file's sound under the next video | CONFIRMED | TestFailedTrackCannotAbandonFileAudio (startup and playing owner). |
| faults-1 | A recovered sound-device error loses its saved sync calibration | CONFIRMED | TestGainFailureDoesNotSkipDeviceCalibration. |
| faults-4 | Ordinary unsuccessful audio opens crash the player process | CONFIRMED | TestFailedAudioOpenCanClose; TestVideoOnlyPlaybackClosesCleanly. |
| longrun-4 | A positive audio offset is lost near the start and stays wrong | CONFIRMED | TestPositiveOffsetNearStart (video starts at 0, 0.1 and 1 seconds). |
| longrun-9 | Leaving a file without audio can crash the player | DUPLICATE of faults-4 | TestVideoOnlyPlaybackClosesCleanly. |
| faults-3 | A subtitle decode failure becomes a successful, permanently incomplete read | CONFIRMED | `TestSubtitleDecodeErrorIsReported` (both reader/cache, normal and injected paths; also rejects a swallowed er |
| longrun-1 | Valid timestamps become negative after about 92 seconds | CONFIRMED | `TestTimestampRescaleWideIntermediate`, `TestDecodeNonunitNUTTimebase`. |
| longrun-2 | An offset timestamp can add an hour to the displayed length | CONFIRMED | `TestDurationIndependentOfTimestampOrigin`, across all three formats with zero, fractional and one-hour origin |
| longrun-3 | Opening or rewinding MPEG-TS loses its first half-second | CONFIRMED | `TestSeekZeroPreservesFirstMPEGTSFrame`, normal open and explicit rewind with zero and one-hour origins. |
| longrun-6 | A tiny origin rounding error discards the first MP4 frame | CONFIRMED | `TestFractionalOriginSeekZero`. |
| longrun-7 | A transport stream jumps back to zero after 26½ hours | CONFIRMED | `TestMPEGTSFirstWrapAfter26Hours` (97,201 exact frame positions, then seeks to zero/one second), `TestTranspor |
| docs-3 | Ordinary repeated pictures can prevent an Ogg video from loading | CONFIRMED | `TestTheoraRepeatedPicturesLoad`, including packet inspection, independent decoding, ordinary open and complet |
| docs-5 | Progressive video can acquire interlacing and the wrong tube rate | CONFIRMED | `TestProgressiveFilmKeepsFilmCadence`, `TestProgressivePALKeepsPALCadence`, `TestCadenceFieldEvidence`, existi |
| faults-5 | A failed text config export still returns success | CONFIRMED | `TestConfigTextExportReportsWriteFailure` (writes 1, 2 and 10, plus JSON control). |
| faults-6 | A failed fullscreen exit leaves the native backend stuck in windowed state | CONFIRMED | `TestFailedFullscreenLeaveKeepsNativeState`. |
| faults-8 | A failed startup probe can bypass its timeout indefinitely | CONFIRMED | `TestFailedProbeCannotWaitForeverOnDescendant`. |
| faults-9 | One failed timing-log write silently stops the rest of the recording | CONFIRMED | `TestTimingLogWriteFailureReportsLostRows` (one warning, two lost rows, no later writes). |
| docs-2 | Recursive telecine scanning skips a video it accepts directly | CONFIRMED | `RecursiveVideoInputs.test_folder_finds_video_accepted_as_a_file`. |
| docs-9 | An atomic config edit rejects valid changes to coupled settings | CONFIRMED | `TestAtomicCoupledSettings` (narrowing and widening); existing config command tests also verify invalid-key ag |
| docs-10 | An unavailable explicit audio track silently selects another one | CONFIRMED | `TestExplicitMissingAudioTrackDoesNotFallBack`; existing audio language preference tests still pass. |
| static-3 | A colon in a local filename can open the wrong video | CONFIRMED | `TestLocalFilenameWithColon` (including plain and JSON inspect), `TestFilePrefixOpensRequestedFile` (different |
| ui-sequences-1 | Fast volume presses lose all but one step | CONFIRMED | `VolumeSequence.test_two_down_presses_before_status_keep_both_steps` in `test_volume_sequence.py`; `VolumeRequ |
| ui-sequences-2 | Turning a pending Source effect back off leaves it on | CONFIRMED | `SourceSequence.test_on_then_off_before_reply_applies_the_last_setting` in `test_source_sequence.py`; it waits |
| ui-sequences-3 | Overlapping shader saves can replace an earlier named shader | CONFIRMED | `SaveSequence.test_colliding_names_during_save_do_not_overwrite_first_shader` in `test_shader_save_sequence.py |
| ui-sequences-4 | Library and media Play controls cannot restart a finished file | CONFIRMED | `EndOfFileSequence` in `test_eof_transport.py` covers library PlayPause, media Play and media PlayPause; `Main |
| ui-sequences-5 | A delayed apply reply falsely confirms newer shader edits | CONFIRMED | `ShaderEditSequence.test_edit_while_apply_waits_remains_unapplied_after_old_reply` in `test_shader_apply_seque |
| ui-sequences-6 | A queued paused-frame grab still runs after playback resumes | CONFIRMED | `StillSequence.test_resume_cancels_grab_waiting_for_worker` in `test_still_cancellation.py`; `StillWorkerCance |
| ui-sequences-7 | A refused Source strength remains marked as the active strength | CONFIRMED | `SourceStatusSequence.test_refused_strength_change_keeps_the_actual_strength_checked`; `MenuAndBar.test_deflic |
| ui-sequences-8 | Some invalid Custom iteration counts raise an exception instead of an error | CONFIRMED | `Settings.test_nonfinite_custom_text_is_refused_without_exception` covers all Custom fields, three nonfinite s |
| ui-sequences-9 | Revisiting a loading episode lets an old cancellation restart the player | CONFIRMED | `RevisitedLoadSequence.test_cancelled_old_load_does_not_restart_new_load_of_same_path`, plus old-retry, old-sa |
| ui-sequences-10 | An old media-control seek moves the new file after opening another folder | CONFIRMED | `MediaIdentitySequence.test_old_file_set_position_is_ignored_after_playlist_replacement` also verifies identit |
| ui-sequences-11 | A quick off/on beam toggle disables automatic beam-on for later starts | CONFIRMED | `BeamIntentSequence.test_off_then_on_before_status_does_not_disable_future_autobeam`, plus reverse-order, refu |
| docs-6 | Space does not replay at EOF when the library has focus | CONFIRMED | `LibraryEndOfFile.test_space_in_library_replays_finished_file`, plus the library button with both pause states |
| docs-1 | Saving an odd-sized rotated video frame fails | CONFIRMED | `OddRotatedScreenshot.test_odd_rotated_source_can_be_saved`; covers 63×47 and 63×48 at 90°, 180° and 270°, che |
| docs-4 | The Dolphin installer can save a launcher pointing nowhere | CONFIRMED | `DesktopCheckoutPath.test_installer_keeps_ampersand_in_checkout_path`, `test_special_paths_launch_the_installe |
| docs-7 | A valid long video name prevents saving a screenshot | DUPLICATE of static-2 | `ScreenshotFilenameLimit.test_valid_multibyte_video_name_can_be_captured`, `test_duplicate_capture_also_reserv |
| docs-8 | Videos offered by Dolphin can be discarded by the library | CONFIRMED | `AdvertisedVideoInput.test_dolphin_ogm_input_is_queued`; verifies native inspection, direct-file expansion, fo |
| static-1 | Resuming playback can leave a still-image extraction running | CONFIRMED | all five `StillSpawnCancellation` tests, including resume/shutdown during spawn, published-handle cancellation |
| static-2 | A legal video filename can prevent saving its screenshot | CONFIRMED | `ScreenshotFilenameLimit.test_valid_multibyte_video_name_can_be_captured`, `test_duplicate_capture_also_reserv |
| static-4 | A failed or cancelled grab prevents refreshing an older still | CONFIRMED | all three `UnsuccessfulStillDeduplication` tests: cancelled retry, failed retry and return to a cached spot be |
| static-5 | Saving the ß hotkey changes it into a different key | CONFIRMED | `UnicodeHotkeyPersistence.test_captured_sharp_s_keeps_its_identity_after_save`, `test_display_casing_round_tri |
| static-6 | Saving an emoji hotkey makes every custom binding unreadable | CONFIRMED | `SupplementaryHotkeyPersistence.test_accepted_unicode_key_keeps_existing_bindings_readable`, `test_toml_string |
