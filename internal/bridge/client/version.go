package client

const ProductVersionScript = `format ["%1 %2.%3.%4 %5", productVersion select 0, productVersion select 2, productVersion select 3, productVersion select 4, productVersion select 6]`

// ResolutionScript reads the screen's size and the profile's aspect ratio
// (element 4), which the game fixes when it creates a profile.
const ResolutionScript = `getResolution`
