// The i18n keys of the sentences that say what a profile's checked abilities let it do.
export function profileAbilitySummaryKeys(abilities) {
  const list = Array.isArray(abilities) ? abilities : [];
  const text = list.includes("text");
  const image = list.includes("image");
  const decision = list.includes("decision");
  const transcription = list.includes("transcription");
  const speech = list.includes("speech");
  const alsoTranscription = transcription ? ["settings_llm_abilities_summary_also_transcription"] : [];
  const alsoSpeech = speech ? ["settings_llm_abilities_summary_also_speech"] : [];
  if (text) {
    return [
      "settings_llm_abilities_summary_text",
      ...(image ? ["settings_llm_abilities_summary_also_image"] : []),
      ...(decision ? ["settings_llm_abilities_summary_also_decision"] : []),
      ...alsoTranscription,
      ...alsoSpeech,
    ];
  }
  if (decision) {
    return [
      "settings_llm_abilities_summary_decision_only",
      ...(image ? ["settings_llm_abilities_summary_also_image"] : []),
      ...alsoTranscription,
      ...alsoSpeech,
    ];
  }
  if (image) {
    return ["settings_llm_abilities_summary_image_only", ...alsoTranscription, ...alsoSpeech];
  }
  if (transcription) {
    return ["settings_llm_abilities_summary_transcription_only", ...alsoSpeech];
  }
  return speech ? ["settings_llm_abilities_summary_speech_only"] : [];
}
